//go:build !bindings

package main

import (
	"errors"
	"net/url"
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
		{name: "local HTTP pairing rejected", args: []string{"--server=http://127.0.0.1:18081", "--pair-device"}},
		{name: "missing host", args: []string{"--server", "https:///weknora"}},
		{name: "credentials", args: []string{"--server", "https://user:test-secret@weknora.example.com/"}},
		{name: "query", args: []string{"--server", "https://weknora.example.com/?token=test-secret"}},
		{name: "fragment", args: []string{"--server", "https://weknora.example.com/#test-secret"}},
		{name: "backslash", args: []string{"--server", `https://weknora.example.com\path`}},
		{name: "local file", args: []string{"--server", "file:///C:/WeKnora"}},
		{name: "pair without server", args: []string{"--pair-device"}},
		{name: "pair with code argument", args: []string{"--server", "https://weknora.example.com", "--pair-device", "test-secret"}},
		{name: "pair with insecure server", args: []string{"--server", "http://weknora.example.com", "--pair-device"}},
		{name: "project without pairing", args: []string{"--server", "https://weknora.example.com", "--local-project", "dad10903-b735-43a1-9270-00da6edfc1c2"}},
		{name: "project path as option", args: []string{"--server", "https://weknora.example.com", "--pair-device", "--local-project", `C:\test-secret`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opened []string
			handled, err := runDesktopServer(tc.args, func(rawURL string) error {
				opened = append(opened, rawURL)
				return nil
			}, func(*url.URL, string) error {
				t.Fatal("unexpected pairing")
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
	}, nil)
	if !handled || !errors.Is(err, browserErr) {
		t.Fatalf("runDesktopServer: handled=%t, err=%v", handled, err)
	}
}

func TestRunDesktopServerPairingDoesNotOpenBrowser(t *testing.T) {
	const server = "https://weknora.example.com/base/"
	var paired string
	handled, err := runDesktopServer([]string{"--pair-device", "--server", server}, func(string) error {
		t.Fatal("pairing opened the browser")
		return nil
	}, func(target *url.URL, projectID string) error {
		if projectID != "" {
			t.Fatal("没有授权项目时不应传入项目 ID")
		}
		paired = target.String()
		return nil
	})
	if !handled || err != nil || paired != server {
		t.Fatalf("runDesktopServer: handled=%t, err=%v, paired=%q", handled, err, paired)
	}
}

func TestRunDesktopServerLocalProject(t *testing.T) {
	const projectID = "dad10903-b735-43a1-9270-00da6edfc1c2"
	handled, err := runDesktopServer([]string{"--server", "https://weknora.example.com", "--pair-device", "--local-project", projectID}, nil, func(_ *url.URL, actual string) error {
		if actual != projectID {
			t.Fatal("本地项目 ID 未传入配对入口")
		}
		return nil
	})
	if !handled || err != nil {
		t.Fatalf("handled=%t err=%v", handled, err)
	}
}
