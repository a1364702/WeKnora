//go:build cgo

package desktopdevice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/workspacefiles"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type testWorkspaceModel func(context.Context, []workspaceturn.ModelMessage, []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error)

func (model testWorkspaceModel) Complete(ctx context.Context, messages []workspaceturn.ModelMessage, tools []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error) {
	return model(ctx, messages, tools)
}

func testTurnRelay(t *testing.T, db *gorm.DB) {
	login := func(user string, tenant uint64) context.Context {
		ctx := types.WithCaller(t.Context(), types.Caller{TenantID: tenant, UserID: user})
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
		return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	}
	ctx, otherTenant, otherUser := login("alice", 7), login("alice", 8), login("bob", 7)
	web, worker := NewHandler(db), NewHandler(db.Session(&gorm.Session{NewDB: true}))
	local, err := worker.devices.register(ctx, "alice-web", "", "Local relay")
	require.NoError(t, err)
	cloud, err := worker.devices.register(ctx, "alice-web", "", "Cloud relay")
	require.NoError(t, err)
	foreign, err := worker.devices.register(otherTenant, "alice-workspace-8", "", "Other workspace")
	require.NoError(t, err)
	newJob := func() workspaceturn.Job {
		t.Helper()
		job := workspaceturn.Job{ID: uuid.NewString(), SessionID: uuid.NewString(), ProjectID: uuid.NewString(), Query: "private query"}
		require.NoError(t, db.Exec(`INSERT INTO sessions (id, user_id, tenant_id) VALUES (?, 'alice', 7)`, job.SessionID).Error)
		require.NoError(t, db.Exec(`INSERT INTO messages (id, session_id, role) VALUES (?, ?, 'assistant')`, job.ID, job.SessionID).Error)
		return job
	}
	executionOnline := func(deviceID string) bool {
		t.Helper()
		devices, err := web.devices.list(ctx)
		require.NoError(t, err)
		for _, device := range devices {
			if device.ID == deviceID {
				return device.ExecutionOnline
			}
		}
		t.Fatalf("device %s is missing", deviceID)
		return false
	}
	engine := gin.New()
	engine.POST("/turns/claim", worker.ClaimTurn)
	engine.GET("/turns/:id", worker.CheckTurn)
	engine.POST("/turns/:id/events", worker.ReportTurn)
	call := func(method, path, credential, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "/turns/"+path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+credential)
		request.Header.Set("X-Tenant-ID", "8")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		return response
	}
	noPayload := func(id string) {
		t.Helper()
		var count int
		require.NoError(t, db.Raw(`SELECT COUNT(*) FROM desktop_turns WHERE id = ? AND job IS NOT NULL`, id).Scan(&count).Error)
		require.Zero(t, count)
		require.NoError(t, db.Raw(`SELECT COUNT(*) FROM desktop_turn_events WHERE turn_id = ? AND payload IS NOT NULL`, id).Scan(&count).Error)
		require.Zero(t, count)
	}
	poll := func(device registeredDevice, kind string, busy bool) *workspaceturn.Job {
		t.Helper()
		job, err := worker.devices.claimTurn(ctx, device.Credential, kind, busy)
		require.NoError(t, err)
		return job
	}
	report := func(device registeredDevice, id string, update workspaceturn.Update) error {
		return worker.devices.reportTurn(ctx, device.Credential, id, update)
	}
	answer := workspaceturn.Update{Sequence: 1, Kind: workspaceturn.KindAnswer, Content: "private answer"}

	t.Run("PollReadinessAndExactOwner", func(t *testing.T) {
		job := newJob()
		localID := local.Device.ID
		require.False(t, executionOnline(localID))
		_, err := worker.devices.heartbeat(ctx, local.Credential, 1)
		require.NoError(t, err)
		require.False(t, executionOnline(localID))
		require.ErrorIs(t, web.EnqueueTurn(ctx, "local", localID, job), ErrExecutionOffline)
		response := call(http.MethodPost, "claim", "alice-web", `{"kind":"local"}`)
		require.Equal(t, http.StatusUnauthorized, response.Code)
		response = call(http.MethodPost, "claim", local.Credential, `{"kind":"local","busy":true}`)
		require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
		require.True(t, executionOnline(localID))
		require.NoError(t, db.Exec(`UPDATE desktop_devices SET execution_poll_at = ? WHERE id = ?`, time.Now().UTC().Add(-2*executionPollTTL), localID).Error)
		require.False(t, executionOnline(localID))
		require.ErrorIs(t, web.EnqueueTurn(ctx, "local", localID, job), ErrExecutionOffline)
		require.Nil(t, poll(local, "local", false))
		require.Nil(t, poll(cloud, "cloud", false))
		require.Nil(t, poll(foreign, "local", false))
		require.ErrorIs(t, web.EnqueueTurn(ctx, "cloud", localID, job), ErrExecutionOffline)
		require.ErrorIs(t, web.EnqueueTurn(otherUser, "local", localID, job), ErrExecutionOffline)
		require.ErrorIs(t, web.EnqueueTurn(otherTenant, "local", localID, job), ErrExecutionOffline)
		require.ErrorIs(t, web.EnqueueTurn(ctx, "local", foreign.Device.ID, job), ErrExecutionOffline)
		require.ErrorIs(t, web.EnqueueTurn(types.WithPrincipalAuthSource(ctx, "api_key"), "local", localID, job), errForbidden)
		require.NoError(t, db.Exec(`UPDATE tenant_members SET role = 'viewer' WHERE tenant_id = 7 AND user_id = 'alice'`).Error)
		require.False(t, executionOnline(localID))
		require.ErrorIs(t, web.EnqueueTurn(ctx, "local", localID, job), ErrExecutionOffline)
		require.NoError(t, db.Exec(`UPDATE tenant_members SET role = 'owner' WHERE tenant_id = 7 AND user_id = 'alice'`).Error)
		require.NoError(t, web.EnqueueTurn(ctx, "local", localID, job))
		require.Nil(t, poll(local, "local", true))
		require.Nil(t, poll(cloud, "cloud", false))
		require.Nil(t, poll(foreign, "local", false))
		web.CancelTurn(ctx, job.ID)
		noPayload(job.ID)
	})

	t.Run("ClaimOnceAndRetryInOrder", func(t *testing.T) {
		job := newJob()
		require.NoError(t, web.EnqueueTurn(ctx, "cloud", cloud.Device.ID, job))
		const claimAttempts = 4
		results := make(chan *httptest.ResponseRecorder, claimAttempts)
		for range claimAttempts {
			go func() { results <- call(http.MethodPost, "claim", cloud.Credential, `{"kind":"cloud"}`) }()
		}
		claims := 0
		for range claimAttempts {
			response := <-results
			if response.Code != http.StatusOK {
				require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
				continue
			}
			claims++
			var output struct {
				Success bool              `json:"success"`
				Data    workspaceturn.Job `json:"data"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &output))
			require.True(t, output.Success)
			require.Equal(t, job, output.Data)
		}
		require.Equal(t, 1, claims)
		noPayload(job.ID)
		require.Equal(t, http.StatusNoContent, call(http.MethodGet, job.ID, cloud.Credential, "").Code)
		require.Equal(t, http.StatusNotFound, call(http.MethodGet, job.ID, local.Credential, "").Code)
		require.ErrorIs(t, report(local, job.ID, answer), errTurnUnavailable)
		oversized := `{"sequence":1,"kind":"answer","content":"` + strings.Repeat("x", 6*turnAnswerLimit+4096) + `"}`
		require.Equal(t, http.StatusBadRequest, call(http.MethodPost, job.ID+"/events", cloud.Credential, oversized).Code)
		tool := workspaceturn.Update{Sequence: 1, Kind: workspaceturn.KindToolCall, Tool: "read_file", CallID: "call-1", Content: "not relayed"}
		final := answer
		final.Sequence = 2
		require.ErrorIs(t, report(cloud, job.ID, final), errTurnSequence)
		require.NoError(t, report(cloud, job.ID, tool))
		require.NoError(t, report(cloud, job.ID, tool))
		conflicting := tool
		conflicting.Content = "different"
		require.ErrorIs(t, report(cloud, job.ID, conflicting), errTurnSequence)
		body, err := json.Marshal(final)
		require.NoError(t, err)
		response := call(http.MethodPost, job.ID+"/events", cloud.Credential, string(body))
		require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
		require.NoError(t, report(cloud, job.ID, final))
		require.Equal(t, http.StatusNotFound, call(http.MethodGet, job.ID, cloud.Credential, "").Code)
		var updates []workspaceturn.Update
		require.NoError(t, web.WaitTurn(ctx, job.ID, func(update workspaceturn.Update) error {
			updates = append(updates, update)
			return nil
		}))
		tool.Content = ""
		require.Equal(t, []workspaceturn.Update{tool, final}, updates)
		noPayload(job.ID)
		require.NoError(t, report(cloud, job.ID, final))
		require.Error(t, web.EnqueueTurn(ctx, "cloud", cloud.Device.ID, job))
		require.Nil(t, poll(cloud, "cloud", false))
	})

	t.Run("CancellationExpirationAndCredentialRotation", func(t *testing.T) {
		noEvents := func(workspaceturn.Update) error { t.Fatal("unexpected event"); return nil }
		pending := newJob()
		require.NoError(t, web.EnqueueTurn(ctx, "local", local.Device.ID, pending))
		require.NoError(t, db.Exec(`UPDATE desktop_turns SET expires_at = ? WHERE id = ?`, time.Now().UTC().Add(-time.Second), pending.ID).Error)
		require.ErrorIs(t, web.WaitTurn(ctx, pending.ID, noEvents), ErrExecutionUnclaimed)
		noPayload(pending.ID)
		require.Nil(t, poll(local, "local", false))

		expired := newJob()
		require.NoError(t, web.EnqueueTurn(ctx, "local", local.Device.ID, expired))
		require.Equal(t, &expired, poll(local, "local", false))
		require.NoError(t, db.Exec(`UPDATE desktop_turns SET expires_at = ? WHERE id = ?`, time.Now().UTC().Add(-time.Second), expired.ID).Error)
		require.ErrorIs(t, report(local, expired.ID, answer), errTurnUnavailable)
		require.Nil(t, poll(local, "local", false))
		require.ErrorIs(t, web.WaitTurn(ctx, expired.ID, noEvents), ErrExecutionInterrupted)
		noPayload(expired.ID)

		cancelled := newJob()
		require.NoError(t, web.EnqueueTurn(ctx, "local", local.Device.ID, cancelled))
		require.Equal(t, &cancelled, poll(local, "local", false))
		web.CancelTurn(otherTenant, cancelled.ID)
		require.NoError(t, worker.devices.checkTurn(ctx, local.Credential, cancelled.ID))
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		require.ErrorIs(t, web.WaitTurn(cancelCtx, cancelled.ID, noEvents), context.Canceled)
		require.ErrorIs(t, worker.devices.checkTurn(ctx, local.Credential, cancelled.ID), errTurnUnavailable)
		require.ErrorIs(t, report(local, cancelled.ID, answer), errTurnUnavailable)
		noPayload(cancelled.ID)

		running := newJob()
		require.NoError(t, web.EnqueueTurn(ctx, "local", local.Device.ID, running))
		require.Equal(t, &running, poll(local, "local", false))
		rotated, err := worker.devices.register(ctx, "alice-web", local.Device.ID, "Rotated")
		require.NoError(t, err)
		require.False(t, executionOnline(local.Device.ID))
		require.ErrorIs(t, report(local, running.ID, answer), errInvalidCredential)
		require.ErrorIs(t, report(rotated, running.ID, answer), errTurnUnavailable)
		require.ErrorIs(t, web.WaitTurn(ctx, running.ID, noEvents), ErrExecutionInterrupted)
		noPayload(running.ID)
		require.Nil(t, poll(rotated, "local", false))
	})

	t.Run("ClaimedTurnRunsModelAndFilesOnExecutor", func(t *testing.T) {
		job := newJob()
		job.Query = "List this directory, create draft.txt, read it, then update it."
		job.History = []workspaceturn.Message{{Role: "user", Content: "Use the acceptance directory."}}
		require.Nil(t, poll(cloud, "cloud", false))
		require.NoError(t, web.EnqueueTurn(ctx, "cloud", cloud.Device.ID, job))
		claimed := poll(cloud, "cloud", false)
		require.Equal(t, job, *claimed)

		folder := t.TempDir()
		workspace, err := workspacefiles.Open(folder, folder)
		require.NoError(t, err)
		defer workspace.Close()
		step := 0
		model := testWorkspaceModel(func(_ context.Context, messages []workspaceturn.ModelMessage, tools []workspaceturn.ToolDefinition) (workspaceturn.ModelMessage, error) {
			require.Len(t, tools, 4)
			require.Equal(t, job.History[0].Content, messages[1].Content)
			require.Equal(t, job.Query, messages[2].Content)
			name, args := "", ""
			switch step {
			case 0:
				name, args = workspacefiles.OpListDirectory, `{}`
			case 1:
				require.Contains(t, messages[len(messages)-1].Content, `"entries":[]`)
				name, args = workspacefiles.OpWriteFile, `{"path":"draft.txt","mode":"create","content":"created on device"}`
			case 2:
				name, args = workspacefiles.OpReadFile, `{"path":"draft.txt"}`
			case 3:
				require.Contains(t, messages[len(messages)-1].Content, "created on device")
				name, args = workspacefiles.OpWriteFile, `{"path":"draft.txt","mode":"update","content":"updated on device"}`
			default:
				return workspaceturn.ModelMessage{Content: "Draft updated."}, nil
			}
			step++
			return workspaceturn.ModelMessage{ToolCalls: []workspaceturn.ToolCall{{ID: uuid.NewString(), Type: "function",
				Function: workspaceturn.CallInput{Name: name, Arguments: args}}}}, nil
		})
		require.NoError(t, workspaceturn.Run(ctx, *claimed, workspace, model, func(update workspaceturn.Update) error {
			return report(cloud, job.ID, update)
		}))
		content, err := os.ReadFile(filepath.Join(folder, "draft.txt"))
		require.NoError(t, err)
		require.Equal(t, "updated on device", string(content))
		var updates []workspaceturn.Update
		require.NoError(t, web.WaitTurn(ctx, job.ID, func(update workspaceturn.Update) error {
			updates = append(updates, update)
			return nil
		}))
		require.Len(t, updates, 9)
		for _, update := range updates[:8] {
			require.Empty(t, update.Content)
		}
		require.Equal(t, "Draft updated.", updates[8].Content)
		noPayload(job.ID)
	})
}
