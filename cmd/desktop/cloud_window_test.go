//go:build !bindings

package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestCloudDesktopUsesPackagedUI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/weknora/api/v1/data" || request.Header.Get("Cookie") != "" || request.Header.Get("Authorization") != "Bearer expected" {
			t.Error("API request was forwarded with the wrong path or credentials")
		}
		if request.URL.Query().Has("redirect") {
			writer.Header().Set("Location", "https://elsewhere.invalid/")
			writer.WriteHeader(http.StatusFound)
			return
		}
		writer.Header().Set("Content-Type", "text/html")
		writer.Header().Set("Set-Cookie", "remote=untrusted")
		_, _ = writer.Write([]byte("<script>remote()</script>"))
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL + "/weknora")
	if err != nil {
		t.Fatal(err)
	}
	handler := cloudDesktopAssets(fstest.MapFS{
		"index.html": {Data: []byte("<head></head><body>local application</body>")},
		"config.js":  {Data: []byte("window.packaged = true;")},
	}, target, "http://127.0.0.1:10000/key")
	for _, name := range []string{"/login", "/platform/chat/3"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, name, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "local application") ||
			!strings.Contains(response.Body.String(), `/wails/runtime.js`) || !strings.Contains(response.Body.String(), `/wails/ipc.js`) {
			t.Fatalf("%s did not return the packaged UI: %d", name, response.Code)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/config.js", nil))
	if !strings.Contains(response.Body.String(), "window.packaged = true;") || !strings.Contains(response.Body.String(), "__WEKNORA_DESKTOP_CLOUD__") {
		t.Fatal("missing desktop configuration")
	}
	for _, scenario := range []struct {
		path, fetchMode string
		code            int
	}{
		{"/api/v1/data", "navigate", http.StatusNotFound},
		{"/api/v1/data?redirect=1", "cors", http.StatusBadGateway},
		{"/api/v1/data", "cors", http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodGet, scenario.path, nil)
		request.Header.Set("Sec-Fetch-Mode", scenario.fetchMode)
		request.Header.Set("Cookie", "local=session")
		request.Header.Set("Authorization", "Bearer expected")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != scenario.code || response.Header().Get("Set-Cookie") != "" || response.Header().Get("Location") != "" {
			t.Fatalf("unexpected proxy response for %s: %d %v", scenario.path, response.Code, response.Header())
		}
		if scenario.code == http.StatusOK && (response.Header().Get("Content-Type") != "application/octet-stream" || response.Header().Get("X-Content-Type-Options") != "nosniff") {
			t.Fatal("the upstream HTML is not isolated from the packaged UI")
		}
	}
}

func TestCloudDesktopStreamsWithoutWaitingForResponseEnd(t *testing.T) {
	upstreamDone := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = writer.Write([]byte("data: first\n\n"))
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
		close(upstreamDone)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	relay := httptest.NewUnstartedServer(nil)
	relay.Config.Handler = cloudDesktopStreams(relay.Listener.Addr().String(), "/instance", cloudAPIProxy(target))
	relay.Start()
	defer relay.Close()
	if response, err := relay.Client().Get(relay.URL + "/instance/api/v1/events"); err != nil {
		t.Fatal(err)
	} else {
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Fatal("stream relay must require the desktop origin")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, relay.URL+"/instance/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", desktopWebViewOrigin)
	response, err := relay.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || line != "data: first\n" {
		t.Fatalf("stream did not deliver first event: %q (%v)", line, err)
	}
	cancel()
	select {
	case <-upstreamDone:
	case <-time.After(time.Second):
		t.Fatal("closing the browser stream did not cancel upstream")
	}
}
