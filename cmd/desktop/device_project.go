//go:build !bindings

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const localProjectTextLimit = 64 << 10

type desktopLocalProject struct {
	id   string                      // 用户在本机指定且确认的项目 ID。
	read func(string) (string, bool) // 只从已授权目录读取相对路径；失败时不返回任何内容。
}

// desktopProjectFolder 的操作共享一份已验证的目录句柄，调用方用完后必须释放句柄。
type desktopProjectFolder struct {
	identity string                                          // 从句柄取得的卷和目录身份，用于重新打开时复核授权。
	read     func(string) (string, bool)                     // 只读受限的相对路径，失败不返回内容。
	list     func(string) ([]desktopFolderEntry, bool, bool) // 返回直接子项、是否截断、操作是否成功；"." 表示根目录。
	close    func()                                          // 释放根句柄，此后不得再读或枚举。
}

type desktopFolderEntry struct {
	Name string `json:"name"` // 直接子项的名称。
	Kind string `json:"kind"` // 枚举结果类型：file 或 directory。
}

// confirmDesktopProject 只从本机控制台接受目录和明确确认，目录不进入 HTTP 请求或输出。
func confirmDesktopProject(input *os.File, output io.Writer, host, projectID string) (func(string) (string, bool), func(), error) {
	restore, err := hideDeviceInput(input)
	if err != nil {
		return nil, nil, errors.New("无法隐藏目录输入")
	}
	defer restore()
	fmt.Fprintf(output, "服务器 %s 将能从项目 %s 的所选目录远程只读。读取的本机文本（每次最多 64 KiB）会上传服务器并留存。只授权准备分享的目录。\n", host, projectID)
	fmt.Fprint(output, "请输入本机目录的绝对路径（不回显，Ctrl+C 取消）：")
	line := bufio.NewReader(input)
	dir, err := readDeviceLine(line, 4096)
	fmt.Fprintln(output)
	if err != nil || dir == "" {
		return nil, nil, err
	}
	fmt.Fprint(output, "输入 YES 确认远程只读和文本上传（不回显）：")
	yes, err := readDeviceLine(line, 8)
	fmt.Fprintln(output)
	if err != nil || yes != "YES" {
		return nil, nil, err
	}
	return openProjectReadRoot(dir)
}

func validProjectComponent(part string) bool {
	if part == "" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "$") || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") || strings.ContainsAny(part, `<>:"\|?*~`) || strings.ContainsFunc(part, unicode.IsControl) {
		return false
	}
	stem, _, _ := strings.Cut(strings.ToLower(part), ".")
	stem = strings.TrimSpace(stem)
	switch stem {
	case "con", "prn", "aux", "nul", "conin$", "conout$", "windows", "programdata", "program files", "program files (x86)", "system volume information", "appdata", "local settings", "keychains", "ssh", "gpg", "aws", "azure", "kube", "vault", "sam", "ntuser", "shadow", "passwd", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
		return false
	}
	if strings.HasPrefix(stem, "com") || strings.HasPrefix(stem, "lpt") {
		if digits := stem[3:]; len([]rune(digits)) == 1 && strings.Contains("0123456789¹²³", digits) {
			return false
		}
	}
	return !strings.Contains(stem, "credential") && !strings.Contains(stem, "secret") && !strings.Contains(stem, "password") &&
		!strings.HasPrefix(stem, "token") && !strings.Contains(stem, "api_key") && !strings.Contains(stem, "apikey")
}

func validProjectReadPath(name string) bool {
	if !utf8.ValidString(name) || len(name) > 1024 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !validProjectComponent(part) {
			return false
		}
	}
	base := name[strings.LastIndexByte(name, '/')+1:]
	extension := strings.ToLower(base[strings.LastIndexByte(base, '.')+1:])
	switch extension {
	case "pem", "key", "pfx", "p12", "ppk", "kdbx", "sqlite", "db", "crt", "cer":
		return false
	}
	return true
}

// run 依次绑定、认领、回传；结果重试始终使用内存中的同一份结果，已认领 ID 不再读取。
func (project *desktopLocalProject) run(ctx context.Context, post func(string, string, any) (*http.Response, error), credential string, output io.Writer, retry time.Duration) {
	type jobResult struct {
		Status  string  `json:"status"`            // 安全失败时只发送 failed。
		Content *string `json:"content,omitempty"` // 成功后保存待回传文本；空文件也有结果。
	}
	bound := false
	seen := make(map[string]struct{})
	var pendingID string
	var pending jobResult
	for ctx.Err() == nil {
		endpoint, payload := "project-bindings", any(map[string]string{"project_id": project.id})
		if pendingID != "" {
			endpoint, payload = "project-jobs/"+pendingID+"/result", pending
		} else if bound {
			endpoint, payload = "project-jobs/claim", struct{}{}
		}
		response, err := post(endpoint, credential, payload)
		if err == nil {
			status := response.StatusCode
			var claim struct {
				Data struct {
					ID        string `json:"id"`         // 回传结果前必须验证的任务 UUID。
					ProjectID string `json:"project_id"` // 任务所属项目，必须匹配本机授权。
					Path      string `json:"path"`       // 不可信的项目相对路径。
				} `json:"data"` // 服务端认领响应。
			}
			if endpoint == "project-jobs/claim" && status == http.StatusOK {
				err = json.NewDecoder(io.LimitReader(response.Body, 8<<10)).Decode(&claim)
			}
			_ = response.Body.Close()
			switch {
			case status == http.StatusTooManyRequests || status >= 500:
			case pendingID != "" && (status == http.StatusNoContent || status == http.StatusNotFound):
				pendingID, pending = "", jobResult{}
			case !bound && status == http.StatusNoContent:
				bound = true
				fmt.Fprintln(output, "本地项目已授权远程只读。")
				continue
			case endpoint == "project-jobs/claim" && status == http.StatusNoContent:
			case endpoint == "project-jobs/claim" && status == http.StatusOK:
				jobID, parseErr := uuid.Parse(claim.Data.ID)
				if err != nil || parseErr != nil || jobID.String() != claim.Data.ID || jobID == uuid.Nil {
					fmt.Fprintln(output, "任务响应无效，已停止本地只读任务。")
					return
				}
				if _, repeated := seen[claim.Data.ID]; repeated {
					break
				}
				if len(seen) == 10000 {
					fmt.Fprintln(output, "本次授权的任务数已达上限，已停止本地只读任务。")
					return
				}
				seen[claim.Data.ID] = struct{}{}
				pendingID, pending = claim.Data.ID, jobResult{Status: "failed"}
				if ctx.Err() == nil && claim.Data.ProjectID == project.id && validProjectReadPath(claim.Data.Path) {
					if text, ok := project.read(claim.Data.Path); ok {
						pending = jobResult{Status: "completed", Content: &text}
					}
				}
				continue
			default:
				fmt.Fprintf(output, "服务器拒绝本地只读任务（HTTP %d），已停止。\n", status)
				return
			}
		}
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
