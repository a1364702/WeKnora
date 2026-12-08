//go:build !bindings

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// runDesktopServer 处理服务器启动参数；没有参数时交给 Lite 原有入口。
func runDesktopServer(args []string, openURL func(string) error, pairDevice func(*url.URL, string) error) (handled bool, err error) {
	if len(args) == 0 {
		return false, nil
	}

	flags := flag.NewFlagSet("WeKnora Lite", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	server := flags.String("server", "", "WeKnora 服务器地址")
	pair := flags.Bool("pair-device", false, "在本机输入配对码并保持设备在线")
	project := flags.String("local-project", "", "授权远程只读的本地项目 ID")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *server == "" {
		return true, errors.New("用法：WeKnora Lite --server https://weknora.example.com [--pair-device [--local-project PROJECT_ID]]")
	}
	if *project != "" && (!*pair || uuid.Validate(*project) != nil || len(*project) != 36) {
		return true, errors.New("--local-project 需要与 --pair-device 同用，并填写项目 UUID")
	}

	// 仅本机测试允许直连环回 HTTP，配对和其他服务器仍要求 HTTPS。
	if strings.ContainsAny(*server, `\?#`) {
		return true, errors.New("服务器地址不能含反斜杠、查询参数或片段")
	}
	target, parseErr := url.Parse(*server)
	if parseErr != nil || target.Hostname() == "" || target.User != nil {
		return true, errors.New("请输入不带用户名和密码的服务器地址")
	}
	if target.Scheme != "https" {
		address, addressErr := netip.ParseAddr(target.Hostname())
		if *pair || target.Scheme != "http" || addressErr != nil || !address.IsLoopback() || address.Zone() != "" {
			return true, errors.New("服务器须使用 HTTPS；仅本机测试可使用环回 IP 的 HTTP 地址")
		}
	}
	if *pair {
		return true, pairDevice(target, strings.ToLower(*project))
	}

	// 地址校验供云端窗口和系统浏览器共用，具体打开方式由桌面入口决定。
	if err := openURL(target.String()); err != nil {
		return true, fmt.Errorf("打开服务器失败：%w", err)
	}
	return true, nil
}
