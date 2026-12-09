//go:build !bindings

package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/Tencent/WeKnora/internal/workspaceworker"
)

type desktopTurnWorker struct {
	worker *workspaceworker.Worker
	client *workspaceworker.Client
}

// 旧项目 UI 的只读授权和回合工作区配置独立；配置错误只停用回合执行。
func newDesktopTurnWorker(target *url.URL, deviceHTTP *http.Client, profile string) *desktopTurnWorker {
	if !localProjectReadsAvailable {
		return nil
	}
	worker, err := workspaceworker.FromEnv(filepath.Dir(profile))
	if err != nil {
		log.Printf("workspace turn worker disabled: %v", err)
		return nil
	}
	if worker == nil {
		return nil
	}
	client, err := workspaceworker.NewClient(target.String(), deviceHTTP.Transport)
	if err != nil {
		_ = worker.Close()
		log.Printf("workspace turn worker disabled: %v", err)
		return nil
	}
	return &desktopTurnWorker{worker: worker, client: client}
}

func (turns *desktopTurnWorker) start(login context.Context, credential string) context.CancelFunc {
	ctx, cancel := context.WithCancel(login)
	go func() {
		defer cancel()
		_ = turns.worker.Run(ctx, turns.client, credential, workspaceworker.KindLocal)
	}()
	return cancel
}
