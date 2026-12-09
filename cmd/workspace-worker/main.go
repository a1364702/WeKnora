//go:build linux

package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Tencent/WeKnora/internal/workspaceworker"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

// 云端进程的身份与目录来自本机服务配置，不采用回合中的项目或本地设备资料。
func run(ctx context.Context) error {
	server := strings.TrimSpace(os.Getenv("WEKNORA_WORKSPACE_SERVER"))
	user := strings.TrimSpace(os.Getenv("WEKNORA_WORKSPACE_USER_ID"))
	tenant, _ := strconv.ParseUint(os.Getenv("WEKNORA_WORKSPACE_TENANT_ID"), 10, 64)
	token := os.Getenv("WEKNORA_WORKSPACE_LOGIN_TOKEN")
	if user == "" || tenant == 0 || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return errors.New("set WEKNORA_WORKSPACE_USER_ID, WEKNORA_WORKSPACE_TENANT_ID and WEKNORA_WORKSPACE_LOGIN_TOKEN")
	}
	client, err := workspaceworker.NewClient(server, nil)
	if err != nil {
		return err
	}
	stateDir := os.Getenv("WEKNORA_WORKSPACE_STATE_DIR")
	state, err := openState(stateDir)
	if err != nil {
		return err
	}
	defer state.close()
	worker, err := workspaceworker.FromEnv(stateDir)
	if err != nil {
		return err
	}
	if worker == nil {
		return errors.New("set WEKNORA_WORKSPACE_CWD and WEKNORA_WORKSPACE_ROOTS")
	}
	defer worker.Close()

	identity := workerIdentity{Server: strings.TrimRight(server, "/"), User: user, Tenant: tenant}
	identity.ID, err = state.deviceID(identity)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(os.Getenv("WEKNORA_WORKSPACE_DEVICE_NAME"))
	if name == "" {
		hostname, _ := os.Hostname()
		name = strings.TrimSpace("WeKnora Cloud " + hostname)
	}
	id, credential, err := client.Register(ctx, token, user, tenant, identity.ID, name)
	if err != nil {
		return err
	}
	defer client.Disconnect(credential)
	if identity.ID == "" {
		identity.ID = id
		if err := state.save(identity); err != nil {
			return err
		}
	}
	if err := client.Heartbeat(ctx, credential, 1); err != nil {
		return err
	}

	lease, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = worker.Run(lease, client, credential, workspaceworker.KindCloud)
	}()
	defer func() {
		cancel()
		<-done
	}()
	// 设备续租不等待模型或回合 API；发生超时也不重用可能已提交的序号。
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for sequence := int64(2); ; sequence++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return runErr
		case <-timer.C:
			err := client.Heartbeat(lease, credential, sequence)
			if errors.Is(err, workspaceworker.ErrLeaseLost) {
				return err
			}
			if err != nil {
				timer.Reset(5 * time.Second)
			} else {
				timer.Reset(20 * time.Second)
			}
		}
	}
}
