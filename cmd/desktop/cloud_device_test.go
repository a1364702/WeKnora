//go:build !bindings

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCloudDeviceClientDoesNotFollowRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirected" {
			t.Error("device client followed a redirect")
			return
		}
		http.Redirect(writer, request, "/redirected", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := newDeviceHTTPClient()
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/register", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-access-token")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusTemporaryRedirect)
	}
}

func TestCloudDeviceReconnectsAndDisconnects(t *testing.T) {
	deviceID, userID := uuid.NewString(), uuid.NewString()
	var registrations, disconnects atomic.Int32
	heartbeat := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		authorization := request.Header.Get("Authorization")
		switch request.URL.Path {
		case "/api/v1/devices/register":
			var input map[string]string
			if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			if authorization != "Bearer user-token" || request.Header.Get("X-Tenant-ID") != "17" {
				t.Error("registration lost the login scope")
			}
			attempt := registrations.Add(1)
			if (attempt == 1 && input["device_id"] != "") || (attempt == 2 && input["device_id"] != deviceID) {
				t.Errorf("registration %d attempted to restore a wrong device", attempt)
			}
			writer.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"device": map[string]string{"id": deviceID}, "credential": "wd2_device-token", "user_id": userID, "tenant_id": 17,
			}})
		case "/api/v1/devices/heartbeat", "/api/v1/devices/project-jobs/claim", "/api/v1/devices/disconnect":
			if authorization != "Bearer wd2_device-token" || request.Header.Get("X-Tenant-ID") != "" {
				t.Error("worker forwarded the wrong credential")
			}
			writer.WriteHeader(http.StatusNoContent)
			if request.URL.Path == "/api/v1/devices/heartbeat" {
				heartbeat <- struct{}{}
			}
			if request.URL.Path == "/api/v1/devices/disconnect" {
				disconnects.Add(1)
			}
		default:
			t.Errorf("unexpected request %s", request.URL.Path)
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	for index := 0; index < 2; index++ {
		app := &CloudApp{device: &cloudDevice{target: target, client: server.Client(), profile: profile}}
		app.SyncCloudDevice("user-token", userID, "17")
		select {
		case <-heartbeat:
		case <-time.After(5 * time.Second):
			app.EndCloudDevice()
			t.Fatal("registered device never sent a heartbeat")
		}
		deadline := time.Now().Add(time.Second)
		for app.GetCloudDeviceStatus(userID, "17").Status != "online" && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if app.GetCloudDeviceStatus(userID, "17").ID != deviceID || app.GetCloudDeviceStatus(userID, "18").ID != "" || app.GetCloudDeviceStatus("other-user", "17").ID != "" {
			t.Fatal("the desktop did not return the connected device only to the current scope")
		}
		app.EndCloudDevice()
		if app.GetCloudDeviceStatus(userID, "17").ID != "" {
			t.Fatal("the desktop returned an ID after sign-out")
		}
	}
	if registrations.Load() != 2 || disconnects.Load() != 2 {
		t.Fatalf("expected two connections and two disconnects, got %d and %d", registrations.Load(), disconnects.Load())
	}
}

func TestCloudDeviceDistinguishesMissingRoutesFromLoginFailure(t *testing.T) {
	for _, scenario := range []struct{ name, heartbeatError, expected string }{
		{"missing routes", "Unauthorized: missing authentication", "unavailable"},
		{"expired login", "invalid or revoked device credential", "authentication"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.WriteHeader(http.StatusUnauthorized)
				if request.URL.Path == "/api/v1/devices/heartbeat" {
					if request.Header.Get("Authorization") != "" {
						t.Error("route check must not send the login token")
					}
					_ = json.NewEncoder(writer).Encode(map[string]string{"error": scenario.heartbeatError})
				}
			}))
			defer server.Close()
			target, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			app := &CloudApp{device: &cloudDevice{target: target, client: server.Client(), profile: t.TempDir()}}
			app.SyncCloudDevice("user-token", "owner", "17")
			defer app.EndCloudDevice()
			deadline := time.Now().Add(3 * time.Second)
			status := app.GetCloudDeviceStatus("owner", "17")
			for status.Status == "connecting" && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
				status = app.GetCloudDeviceStatus("owner", "17")
			}
			if status.ID != "" || status.Status != scenario.expected {
				t.Fatalf("unexpected device status %+v", status)
			}
		})
	}
}
