//go:build !bindings

package main

import (
	"errors"
	"strings"
	"testing"
)

func TestRunDesktopServer(t *testing.T) {
	for _, tc := range []struct {
		name string   // 用例名称。
		args []string // 从命令行传入的参数。
		want string   // 应打开的地址；为空时不打开浏览器。
	}{
		{name: "lite"},
		{name: "https", args: []string{"--server", "https://weknora.example.com"}, want: "https://weknora.example.com"},
		{name: "path and port", args: []string{"--server=https://weknora.example.com:8443/weknora/"}, want: "https://weknora.example.com:8443/weknora/"},
		{name: "ipv6", args: []string{"--server", "https://[::1]:8443/"}, want: "https://[::1]:8443/"},
		{name: "missing", args: []string{"--server"}},
		{name: "empty", args: []string{"--server="}},
		{name: "unknown flag", args: []string{"--sever", "https://weknora.example.com"}},
		{name: "extra argument", args: []string{"--server", "https://weknora.example.com", "extra"}},
		{name: "plain HTTP", args: []string{"--server", "http://weknora.example.com"}},
		{name: "local HTTP", args: []string{"--server", "http://127.0.0.1:18081"}, want: "http://127.0.0.1:18081"},
		{name: "local IPv6 HTTP", args: []string{"--server=http://[::1]:18081"}, want: "http://[::1]:18081"},
		{name: "missing host", args: []string{"--server", "https:///weknora"}},
		{name: "credentials", args: []string{"--server", "https://user:test-secret@weknora.example.com/"}},
		{name: "query", args: []string{"--server", "https://weknora.example.com/?token=test-secret"}},
		{name: "fragment", args: []string{"--server", "https://weknora.example.com/#test-secret"}},
		{name: "backslash", args: []string{"--server", `https://weknora.example.com\path`}},
		{name: "local file", args: []string{"--server", "file:///C:/WeKnora"}},
		{name: "removed pairing flag", args: []string{"--server", "https://weknora.example.com", "--pair-device"}},
		{name: "removed project flag", args: []string{"--server", "https://weknora.example.com", "--local-project", "dad10903-b735-43a1-9270-00da6edfc1c2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opened []string
			handled, err := runDesktopServer(tc.args, func(rawURL string) error {
				opened = append(opened, rawURL)
				return nil
			})
			wantHandled := len(tc.args) != 0
			wantError := wantHandled && tc.want == ""
			if handled != wantHandled || (err != nil) != wantError {
				t.Fatalf("runDesktopServer: handled=%t, err=%v", handled, err)
			}
			if err != nil && strings.Contains(err.Error(), "test-secret") {
				t.Fatal("error exposes a URL credential")
			}
			if tc.want == "" && len(opened) != 0 || tc.want != "" && (len(opened) != 1 || opened[0] != tc.want) {
				t.Fatalf("opened %q, want %q", opened, tc.want)
			}
		})
	}
}

func TestRunDesktopServerReportsBrowserFailure(t *testing.T) {
	browserErr := errors.New("browser unavailable")
	handled, err := runDesktopServer([]string{"--server", "https://weknora.example.com"}, func(string) error {
		return browserErr
	})
	if !handled || !errors.Is(err, browserErr) {
		t.Fatalf("runDesktopServer: handled=%t, err=%v", handled, err)
	}
}
