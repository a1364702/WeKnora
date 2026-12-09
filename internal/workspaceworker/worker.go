package workspaceworker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/workspacefiles"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/google/uuid"
)

const (
	KindLocal = "local"
	KindCloud = "cloud"
)

// ErrLeaseLost 表示设备凭据已不再有效；调用方应终止该租约。
var ErrLeaseLost = errors.New("workspace device lease rejected")

// Worker 在各次设备登录之间复用同一个执行槽和启动时打开的目录授权。
type Worker struct {
	workspace *workspacefiles.Workspace
	model     workspaceturn.Model
	slot      chan struct{}
	poll      time.Duration
	deadline  time.Duration
}

// FromEnv 只接受机器配置的工作目录和文件授权根，不继承当前目录或只读项目授权。
// 两项均未设置时保持禁用；protectedDirs 不允许通过文件工具访问。
func FromEnv(protectedDirs ...string) (*Worker, error) {
	cwd := os.Getenv("WEKNORA_WORKSPACE_CWD")
	rootsEnv := os.Getenv("WEKNORA_WORKSPACE_ROOTS")
	if cwd == "" && rootsEnv == "" {
		return nil, nil
	}
	roots := filepath.SplitList(rootsEnv)
	if !filepath.IsAbs(cwd) || len(roots) == 0 {
		return nil, errors.New("configure WEKNORA_WORKSPACE_CWD and WEKNORA_WORKSPACE_ROOTS with absolute paths")
	}
	for _, name := range roots {
		if !filepath.IsAbs(name) {
			return nil, errors.New("workspace root must be an absolute directory")
		}
		resolved, err := filepath.EvalSymlinks(name)
		if err != nil || filepath.Dir(resolved) == resolved {
			return nil, errors.New("workspace root must be an existing directory and not a filesystem root")
		}
		for _, protected := range protectedDirs {
			if realPath, err := filepath.EvalSymlinks(protected); err == nil {
				protected = realPath
			}
			if containsPath(name, protected) || containsPath(resolved, protected) || containsPath(protected, resolved) {
				return nil, errors.New("workspace roots must not overlap the worker's private state directory")
			}
		}
	}
	model, err := workspaceturn.NewOpenAIModelFromEnv()
	if err != nil {
		return nil, err
	}
	workspace, err := workspacefiles.Open(cwd, roots...)
	if err != nil {
		return nil, err
	}
	return &Worker{workspace: workspace, model: model, slot: make(chan struct{}, 1), poll: 3 * time.Second, deadline: 130 * time.Second}, nil
}

func containsPath(root, name string) bool {
	relative, err := filepath.Rel(root, name)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// Close 释放授权根目录句柄，调用方应先取消执行。
func (worker *Worker) Close() error { return worker.workspace.Close() }

// Run 使用一个设备租约执行回合。状态检查和忙碌通告与模型调用并行，不占用设备心跳。
func (worker *Worker) Run(ctx context.Context, client *Client, credential, kind string) error {
	select {
	case worker.slot <- struct{}{}:
		defer func() { <-worker.slot }()
	case <-ctx.Done():
		return ctx.Err()
	}

	var running <-chan struct{}
	var cancel context.CancelFunc
	defer func() {
		if running != nil {
			cancel()
			<-running
		}
	}()
	var endpoint string
	ticker := time.NewTicker(worker.poll)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if running != nil {
			select {
			case <-running:
				cancel()
				running = nil
			default:
				status, err := client.request(ctx, http.MethodGet, endpoint, credential, 0, nil, nil)
				if status == http.StatusUnauthorized || status == http.StatusForbidden {
					return ErrLeaseLost
				}
				if err != nil || status != http.StatusNoContent {
					cancel()
				}
			}
		}

		input := struct {
			Kind string `json:"kind"`
			Busy bool   `json:"busy,omitempty"`
		}{Kind: kind, Busy: running != nil}
		var reply struct{ Data workspaceturn.Job }
		status, err := client.request(ctx, http.MethodPost, "devices/turns/claim", credential, 0, input, &reply)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return ErrLeaseLost
		}
		if running == nil && err == nil && status == http.StatusOK {
			if id, parseErr := uuid.Parse(reply.Data.ID); parseErr == nil && id.String() == reply.Data.ID {
				endpoint = "devices/turns/" + reply.Data.ID
				turnCtx, stop := context.WithTimeout(ctx, worker.deadline)
				cancel = stop
				done := make(chan struct{})
				running = done
				go func(job workspaceturn.Job, events string) {
					defer close(done)
					_ = workspaceturn.Run(turnCtx, job, worker.workspace, worker.model, func(update workspaceturn.Update) error {
						return client.report(turnCtx, events, credential, update)
					})
				}(reply.Data, endpoint+"/events")
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func (client *Client) report(ctx context.Context, endpoint, credential string, update workspaceturn.Update) error {
	// 中途断开时首次事件可能已经记录，重试必须使用相同序号和内容。
	for attempt := 0; attempt < 2; attempt++ {
		status, err := client.request(ctx, http.MethodPost, endpoint, credential, 0, update, nil)
		if status == http.StatusNoContent && err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if status > 0 && status < http.StatusInternalServerError {
			return fmt.Errorf("workspace event rejected (HTTP %d)", status)
		}
	}
	return errors.New("workspace event delivery failed")
}
