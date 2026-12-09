//go:build !bindings

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/browser"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// defaultDesktopServer 是未设置环境变量时的默认地址；空值保留 Lite 的默认启动方式。
var defaultDesktopServer string

const desktopWebViewOrigin = "http://wails.localhost"

func configuredCloudServer() string {
	if value := strings.TrimSpace(os.Getenv("WEKNORA_DESKTOP_SERVER")); value != "" {
		return value
	}
	return defaultDesktopServer
}

func runCloudDesktop(server string) error {
	target, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil {
		return err
	}

	// 只有安装包里的 UI 可以使用本机桥接；没有离线打包资源时交给系统浏览器。
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	web := os.DirFS(filepath.Join(filepath.Dir(executable), "web"))
	if _, err := fs.Stat(web, "index.html"); err != nil {
		return browser.OpenURL(target.String())
	}

	// 按服务器隔离 WebView 数据及本机设备状态，不在不同云端间复用会话。
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	profile := filepath.Join(base, "WeKnora Desktop", fmt.Sprintf("%x", sha256.Sum256([]byte(target.String()))))

	// Wails 的 Windows 资源处理器缓冲响应；流式请求走仅监听回环的独立入口。
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	streamPath := "/" + uuid.NewString()
	streamBase := "http://" + listener.Addr().String() + streamPath
	streamServer := &http.Server{
		Handler:           cloudDesktopStreams(listener.Addr().String(), streamPath, cloudAPIProxy(target)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = streamServer.Serve(listener) }()
	defer streamServer.Close()

	deviceHTTP := newDeviceHTTPClient()
	turns := newDesktopTurnWorker(target, deviceHTTP, profile)
	if turns != nil {
		defer turns.worker.Close()
	}
	app := &CloudApp{device: &cloudDevice{
		target:  target,
		client:  deviceHTTP,
		profile: profile,
		turns:   turns,
	}}
	return wails.Run(&options.App{
		Title:       "WeKnora",
		Width:       1280,
		Height:      800,
		AssetServer: &assetserver.Options{Handler: cloudDesktopAssets(web, target, streamBase)},
		Windows:     &windows.Options{WebviewUserDataPath: profile},
		OnStartup:   func(ctx context.Context) { app.ctx = ctx },
		OnDomReady: func(ctx context.Context) {
			// 沿用窗口主题和拖动逻辑，再通知打包界面同步设备登录状态。
			wailsruntime.WindowExecJS(ctx, wailsThemeSyncJS)
			wailsruntime.WindowExecJS(ctx, dragHandlerJS)
			wailsruntime.WindowExecJS(ctx, `window.dispatchEvent(new Event('weknora:desktop-ready'))`)
		},
		OnShutdown: func(context.Context) { app.EndCloudDevice() },
		Bind:       []interface{}{app},
	})
}

// cloudAPIProxy 只代理配置的云端 API；远端响应不能写入本机来源的会话状态，也不能作为界面执行。
func cloudAPIProxy(target *url.URL) http.Handler {
	return &httputil.ReverseProxy{
		Transport: newDeviceHTTPClient().Transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(target)
			// 保留业务鉴权头，但不把 WebView 来源、Cookie 或本机桥接令牌发给云端。
			request.Out.Header.Del("Cookie")
			request.Out.Header.Del("Origin")
			request.Out.Header.Del("X-WeKnora-Desktop-Token")
		},
		ModifyResponse: func(response *http.Response) error {
			// 不跟随或透传重定向；仅保留读取 API 数据、媒体及下载所需的响应头。
			if response.StatusCode >= 300 && response.StatusCode < 400 {
				return errors.New("cloud API redirected")
			}
			for name := range response.Header {
				switch http.CanonicalHeaderKey(name) {
				case "Content-Type", "Content-Length", "Content-Encoding", "Content-Disposition",
					"Content-Range", "Accept-Ranges", "Retry-After", "Content-Language":
				default:
					delete(response.Header, name)
				}
			}
			response.Header.Set("Cache-Control", "no-store")
			response.Header.Set("Content-Security-Policy", "sandbox; default-src 'none'")
			response.Header.Set("X-Content-Type-Options", "nosniff")
			kind := strings.ToLower(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0])
			switch kind {
			case "application/json", "application/problem+json", "text/event-stream", "text/plain", "application/pdf",
				"image/png", "image/jpeg", "image/webp", "image/gif", "audio/mpeg", "video/mp4":
			default:
				response.Header.Set("Content-Type", "application/octet-stream")
			}
			return nil
		},
		ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(writer, "Cloud API unavailable", http.StatusBadGateway)
		},
	}
}

// cloudDesktopStreams 在随机回环入口校验主机、WebView 来源和 API 路径，不处理页面导航或协议升级。
func cloudDesktopStreams(host, prefix string, proxy http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		name, ok := strings.CutPrefix(request.URL.Path, prefix)
		if request.Host != host || request.Header.Get("Origin") != desktopWebViewOrigin ||
			!ok || !cloudAPIPath(name) || request.Header.Get("Sec-Fetch-Mode") == "navigate" ||
			request.Header.Get("Upgrade") != "" {
			http.NotFound(writer, request)
			return
		}

		// 来源校验通过后才允许跨源读取，预检不转发到云端。
		writer.Header().Set("Access-Control-Allow-Origin", desktopWebViewOrigin)
		writer.Header().Add("Vary", "Origin")
		if request.Method == http.MethodOptions {
			writer.Header().Set("Access-Control-Allow-Methods", "GET, POST")
			writer.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Tenant-ID, X-Request-ID, Last-Event-ID, X-Embed-Session, X-Embed-Visitor")
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		if request.Method != http.MethodGet && request.Method != http.MethodPost {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		request.URL.Path, request.URL.RawPath = name, ""
		proxy.ServeHTTP(writer, request)
	})
}

func cloudAPIPath(name string) bool {
	return strings.HasPrefix(name, "/api/v1/") && path.Clean(name) == name && !strings.Contains(name, `\`)
}

// cloudDesktopAssets 从安装包提供带桥接的界面，云端只作为 API 数据来源。
func cloudDesktopAssets(web fs.FS, target *url.URL, streamBase string) http.Handler {
	config, _ := json.Marshal(map[string]any{
		"localFiles": localProjectReadsAvailable,
		"server":     target.String(),
		"streamBase": streamBase,
	})
	proxy := cloudAPIProxy(target)
	files := http.FileServer(http.FS(web))

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		name := request.URL.Path
		if cloudAPIPath(name) {
			if request.Header.Get("Sec-Fetch-Mode") == "navigate" || request.Header.Get("Upgrade") != "" {
				http.NotFound(writer, request)
				return
			}
			proxy.ServeHTTP(writer, request)
			return
		}

		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			http.NotFound(writer, request)
			return
		}

		// 保留打包时生成的配置，再补入当前窗口的能力和流式 API 地址。
		if name == "/config.js" {
			writer.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			if packaged, err := fs.ReadFile(web, "config.js"); err == nil {
				_, _ = writer.Write(packaged)
			}
			_, _ = fmt.Fprintf(writer, "\nwindow.__WEKNORA_DESKTOP_CLOUD__ = %s;\n", config)
			return
		}

		// 只为已知的前端路由返回入口，其他请求按安装包内的静态文件处理。
		switch {
		case name == "/" || name == "/index.html" || name == "/login" || name == "/register" ||
			name == "/join" || name == "/knowledgeBase" || name == "/platform":
		case strings.HasPrefix(name, "/platform/") || strings.HasPrefix(name, "/onboarding/"):
		default:
			if !fs.ValidPath(strings.TrimPrefix(name, "/")) {
				http.NotFound(writer, request)
				return
			}
			files.ServeHTTP(writer, request)
			return
		}

		index, err := fs.ReadFile(web, "index.html")
		if err != nil {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Security-Policy", "script-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")

		// Wails v2 只为以斜杠或 index.html 结尾的入口自动注入运行时；直接打开其他前端路由时补齐桥接。
		if !strings.HasSuffix(name, "/") && !strings.HasSuffix(name, "/index.html") {
			entry := string(index)
			index = []byte(strings.Replace(entry, "</head>", `<script src="/wails/runtime.js"></script><script src="/wails/ipc.js"></script></head>`, 1))
		}
		_, _ = writer.Write(index)
	})
}
