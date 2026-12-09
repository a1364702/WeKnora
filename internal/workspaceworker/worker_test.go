package workspaceworker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/workspacefiles"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/google/uuid"
)

type modelFunc func(context.Context, []workspaceturn.ModelMessage, []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error)

func (model modelFunc) Complete(ctx context.Context, messages []workspaceturn.ModelMessage, tools []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error) {
	return model(ctx, messages, tools)
}

func TestPollAndExecuteWithoutOverlap(t *testing.T) {
	dir := t.TempDir()
	workspace, err := workspacefiles.Open(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	first := uuid.NewString()
	second := uuid.NewString()
	started := make(chan struct{})
	stopped := make(chan struct{})
	busy := make(chan struct{})
	reported := make(chan struct{})
	var executionCount, claimCount, reportCount atomic.Int32
	var markBusy, revoke atomic.Bool
	worker := &Worker{
		workspace: workspace, slot: make(chan struct{}, 1), poll: 15 * time.Millisecond, deadline: 4 * time.Second,
		model: modelFunc(func(ctx context.Context, _ []workspaceturn.ModelMessage, _ []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error) {
			if executionCount.Add(1) == 1 {
				close(started)
				<-ctx.Done()
				close(stopped)
				return workspaceturn.ModelMessage{}, ctx.Err()
			}
			select {
			case <-stopped:
			default:
				t.Error("overlapping model turns")
			}
			return workspaceturn.ModelMessage{Content: "finished"}, nil
		}),
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer wd2_test" {
			t.Error("missing device credential")
		}
		if revoke.Load() {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch request.Method + " " + request.URL.Path {
		case "POST /api/v1/devices/turns/claim":
			var input struct {
				Kind string
				Busy bool
			}
			if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.Kind != KindCloud {
				t.Errorf("unexpected claim: %+v, %v", input, err)
			}
			if input.Busy {
				if markBusy.CompareAndSwap(false, true) {
					close(busy)
				}
				writer.WriteHeader(http.StatusNoContent)
				return
			}
			switch claimCount.Add(1) {
			case 1:
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": workspaceturn.Job{ID: first, Query: "first"}})
			case 2:
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": workspaceturn.Job{ID: second, Query: "second"}})
			default:
				writer.WriteHeader(http.StatusNoContent)
			}
		case "GET /api/v1/devices/turns/" + first:
			if markBusy.Load() {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			writer.WriteHeader(http.StatusNoContent)
		case "GET /api/v1/devices/turns/" + second:
			writer.WriteHeader(http.StatusNoContent)
		case "POST /api/v1/devices/turns/" + second + "/events":
			var update workspaceturn.Update
			if err := json.NewDecoder(request.Body).Decode(&update); err != nil || update.Content != "finished" ||
				update.Sequence != 1 || update.Kind != workspaceturn.KindAnswer {
				t.Errorf("unexpected update: %+v, %v", update, err)
			}
			if reportCount.Add(1) == 1 {
				writer.WriteHeader(http.StatusBadGateway)
				return
			}
			writer.WriteHeader(http.StatusNoContent)
			close(reported)
		default:
			t.Errorf("unexpected request: %s %s", request.Method, request.URL.Path)
			writer.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client, err := NewClient(server.URL, server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx, client, "wd2_test", KindCloud) }()
	for _, step := range []struct {
		name string
		done <-chan struct{}
	}{{"model start", started}, {"busy claim", busy}, {"model cancellation", stopped}, {"terminal event retry", reported}} {
		select {
		case <-step.done:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s", step.name)
		}
	}
	revoke.Store(true)
	if err := <-done; !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("revoked lease: %v", err)
	}
}

func TestRegistrationScopeAndHTTPS(t *testing.T) {
	id := uuid.NewString()
	var registrationCount atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/weknora/api/v1/devices/heartbeat" {
			var heartbeat map[string]int64
			if err := json.NewDecoder(request.Body).Decode(&heartbeat); err != nil || heartbeat["sequence"] != 1 ||
				request.Header.Get("Authorization") != "Bearer wd2_issued" || request.Header.Get("X-Tenant-ID") != "" {
				t.Errorf("unexpected heartbeat: %v, %v", heartbeat, err)
			}
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/weknora/api/v1/devices/register" ||
			request.Header.Get("Authorization") != "Bearer web-token" || request.Header.Get("X-Tenant-ID") != "7" {
			t.Errorf("unexpected registration request: %s %s", request.Method, request.URL.Path)
		}
		var input map[string]string
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input["device_id"] != id {
			t.Errorf("device identity was not reused: %v", err)
		}
		if registrationCount.Add(1) > 2 {
			writer.Header().Set("Location", "/redirected")
			writer.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		writer.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
			"device": map[string]string{"id": id}, "credential": "wd2_issued", "user_id": "owner", "tenant_id": 7,
		}})
	}))
	defer server.Close()
	if _, err := NewClient("http://example.com", nil); err == nil {
		t.Fatal("allowed a plaintext registration server")
	}
	client, err := NewClient(server.URL+"/weknora", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Register(t.Context(), "web-token", "another-owner", 7, id, "worker"); err == nil {
		t.Fatal("accepted registration for a different owner")
	}
	registered, credential, err := client.Register(t.Context(), "web-token", "owner", 7, id, "worker")
	if err != nil || registered != id {
		t.Fatalf("failed to restore device: %v", err)
	}
	if err := client.Heartbeat(t.Context(), credential, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Register(t.Context(), "web-token", "owner", 7, id, "worker"); err == nil || registrationCount.Load() != 3 {
		t.Fatal("followed a registration redirect")
	}
}

func TestWorkspacePolicyDoesNotInheritDiskOrState(t *testing.T) {
	t.Setenv("WEKNORA_WORKSPACE_CWD", "")
	t.Setenv("WEKNORA_WORKSPACE_ROOTS", "")
	if worker, err := FromEnv(); worker != nil || err != nil {
		t.Fatalf("unconfigured worker should stay disabled: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("WEKNORA_WORKSPACE_CWD", dir)
	t.Setenv("WEKNORA_WORKSPACE_ROOTS", dir)
	if worker, err := FromEnv(filepath.Join(dir, "private")); worker != nil || err == nil {
		t.Fatal("workspace may not include private worker state")
	}
}
