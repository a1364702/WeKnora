//go:build !bindings

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testDeviceCode = "12345678901234567890123456789012"
const testDeviceCredential = "test-device-credential"

func TestReadDeviceCode(t *testing.T) {
	value, err := readDeviceCode(strings.NewReader(" " + testDeviceCode + "x\b \r"))
	if value != testDeviceCode || err != nil {
		t.Fatal("隐藏输入未正确处理退格和换行")
	}
	value, err = readDeviceCode(strings.NewReader("unfinished\x03"))
	if value != "" || err != nil {
		t.Fatal("Ctrl+C 未取消隐藏输入")
	}
	if _, err := readDeviceCode(strings.NewReader("abc\n")); err == nil {
		t.Fatal("接受了错误长度的配对码")
	}
}

func TestDesktopDevicePairReconnectAndRevoke(t *testing.T) {
	var heartbeats atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" || req.URL.RawQuery != "" {
			t.Error("设备请求方法或格式错误")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.URL.Path {
		case "/base/api/v1/devices/pair":
			var payload map[string]string
			if json.NewDecoder(req.Body).Decode(&payload) != nil || payload["code"] != testDeviceCode || payload["name"] != "Test Desktop" || req.Header.Get("Authorization") != "" {
				t.Error("配对请求内容错误")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			writePairedTestDevice(w)
		case "/base/api/v1/devices/heartbeat":
			index := int(heartbeats.Add(1)) - 1
			sequences := []int{1, 2, 2, 3, 4}
			var payload map[string]int
			if json.NewDecoder(req.Body).Decode(&payload) != nil || index >= len(sequences) || payload["sequence"] != sequences[index] || req.Header.Get("Authorization") != "Bearer "+testDeviceCredential {
				t.Error("心跳缺失、序号错误或授权头错误")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			switch index {
			case 0, 3:
				w.WriteHeader(http.StatusNoContent)
			case 1:
				// 服务器收到心跳后连接断开；客户端用原序号重试。
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close()
				}
			case 2:
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"data":{"last_sequence":2}}`)
			case 4:
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, testDeviceCredential)
			}
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var output bytes.Buffer
	target, _ := url.Parse(server.URL + "/base/")
	err := keepDesktopDeviceOnline(ctx, trustedDeviceTestClient(server), target, testDeviceCode, "Test Desktop", &output, time.Millisecond, time.Millisecond, nil)
	if err == nil || !strings.Contains(err.Error(), "撤销") || heartbeats.Load() != 5 {
		t.Fatalf("未在撤销后停止，心跳数 %d，错误 %v", heartbeats.Load(), err)
	}
	if !strings.Contains(output.String(), "连接中断") || !strings.Contains(output.String(), "连接已恢复") || strings.Contains(output.String()+err.Error(), testDeviceCredential) || strings.Contains(output.String()+err.Error(), testDeviceCode) {
		t.Fatal("重连提示缺失或凭据被输出")
	}
}

func TestDesktopDeviceRejectsRedirect(t *testing.T) {
	for _, test := range []struct {
		name      string // 用例名称。
		heartbeat bool   // 先配对，再在心跳返回重定向。
		crossSite bool   // 重定向目标是否位于其他站点。
	}{
		{name: "same-origin pair"},
		{name: "cross-origin pair", crossSite: true},
		{name: "same-origin heartbeat", heartbeat: true},
		{name: "cross-origin heartbeat", heartbeat: true, crossSite: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var redirects atomic.Int32
			destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				redirects.Add(1)
			}))
			defer destination.Close()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.URL.Path == "/destination":
					redirects.Add(1)
				case test.heartbeat && req.URL.Path == "/api/v1/devices/pair":
					writePairedTestDevice(w)
				default:
					location := "/destination"
					if test.crossSite {
						location = destination.URL + location
					}
					w.Header().Set("Location", location)
					w.WriteHeader(http.StatusTemporaryRedirect)
				}
			}))
			defer server.Close()
			target, _ := url.Parse(server.URL)
			var output bytes.Buffer
			err := keepDesktopDeviceOnline(t.Context(), trustedDeviceTestClient(server), target, testDeviceCode, "Test Desktop", &output, time.Millisecond, time.Millisecond, nil)
			if err == nil || !strings.Contains(err.Error(), "307") || redirects.Load() != 0 {
				t.Fatal("未阻止 HTTP 重定向")
			}
		})
	}
}

func TestDesktopDevicePairTimeoutAndCancel(t *testing.T) {
	for _, shouldCancel := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if shouldCancel {
				cancel()
			}
			// 读取请求后等待客户端断开，不发送响应。
			var payload map[string]string
			_ = json.NewDecoder(req.Body).Decode(&payload)
			<-req.Context().Done()
		}))
		client := trustedDeviceTestClient(server)
		client.Timeout = 250 * time.Millisecond
		target, _ := url.Parse(server.URL)
		var output bytes.Buffer
		err := keepDesktopDeviceOnline(ctx, client, target, testDeviceCode, "Test Desktop", &output, time.Millisecond, time.Millisecond, nil)
		cancel()
		server.Close()
		if (err == nil) != shouldCancel || output.Len() != 0 {
			t.Fatalf("请求超时或主动退出处理错误：cancel=%t, err=%v", shouldCancel, err)
		}
	}
}

func trustedDeviceTestClient(server *httptest.Server) *http.Client {
	client := newDeviceHTTPClient()
	// 只为测试信任 HTTPS 测试服务的证书，保留实际客户端的重定向策略。
	client.Transport.(*http.Transport).TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
	return client
}

func writePairedTestDevice(w http.ResponseWriter) {
	w.WriteHeader(http.StatusCreated)
	fmt.Fprintf(w, `{"success":true,"data":{"credential":%q}}`, testDeviceCredential)
}
