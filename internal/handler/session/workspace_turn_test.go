package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/desktopdevice"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type workspaceRelayStub struct {
	queued chan workspaceturn.Job
	device string
	kind   string
	err    error
}

func (relay *workspaceRelayStub) EnqueueTurn(_ context.Context, kind, deviceID string, job workspaceturn.Job) error {
	relay.kind, relay.device = kind, deviceID
	relay.queued <- job
	return relay.err
}

func (relay *workspaceRelayStub) WaitTurn(_ context.Context, _ string, emit func(workspaceturn.Update) error) error {
	for _, update := range []workspaceturn.Update{
		{Sequence: 1, Kind: workspaceturn.KindToolCall, Tool: "write_file", CallID: "call-1"},
		{Sequence: 2, Kind: workspaceturn.KindToolResult, Tool: "write_file", CallID: "call-1"},
		{Sequence: 3, Kind: workspaceturn.KindAnswer, Content: "Saved on the selected device."},
	} {
		if err := emit(update); err != nil {
			return err
		}
	}
	return nil
}

func (*workspaceRelayStub) CancelTurn(context.Context, string) {}

type workspaceMessageStore struct {
	interfaces.MessageService
	completed chan types.Message
}

func (*workspaceMessageStore) GetRecentMessagesBySession(context.Context, string, int) ([]*types.Message, error) {
	return []*types.Message{
		{Role: "user", Content: "Remember our meeting."},
		{Role: "assistant", Content: "Tuesday.", IsCompleted: true},
	}, nil
}

func (*workspaceMessageStore) CreateMessage(_ context.Context, msg *types.Message) (*types.Message, error) {
	msg.ID = uuid.NewString()
	return msg, nil
}

func (store *workspaceMessageStore) UpdateMessage(_ context.Context, msg *types.Message) error {
	store.completed <- *msg
	return nil
}

func workspaceWebContext(ctx context.Context) context.Context {
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "owner"})
	return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
}

func TestWorkspaceTurnUsesOriginalSessionAndChosenDevice(t *testing.T) {
	for _, offline := range []bool{false, true} {
		name := "remote_reply"
		if offline {
			name = "no_offline_fallback"
		}
		t.Run(name, func(t *testing.T) {
			device := uuid.NewString()
			relay := &workspaceRelayStub{queued: make(chan workspaceturn.Job, 1)}
			if offline {
				relay.err = desktopdevice.ErrExecutionOffline
			}
			messages := &workspaceMessageStore{completed: make(chan types.Message, 1)}
			streams := stream.NewMemoryStreamManager()
			// The stub has no server-side AgentQA or KnowledgeQA implementations.
			handler := &Handler{
				sessionService: &steerOwnedSessionStub{}, messageService: messages,
				streamManager: streams, workspaceTurns: relay,
			}
			router := gin.New()
			router.Use(middleware.ErrorHandler())
			router.POST("/agent-chat/:session_id", handler.AgentQA)
			query := "  List, read, create, and update draft.txt.\n"
			body, err := json.Marshal(CreateKnowledgeQARequest{
				Query: query, ExecutionTarget: "local", ExecutionDeviceID: device, AgentEnabled: true,
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(workspaceWebContext(t.Context()), 5*time.Second)
			defer cancel()
			request := httptest.NewRequest(http.MethodPost, "/agent-chat/existing-session", strings.NewReader(string(body))).WithContext(ctx)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Len(t, relay.queued, 1)
			job := <-relay.queued
			require.Equal(t, "existing-session", job.SessionID)
			require.Equal(t, query, job.Query)
			require.Equal(t, "local", relay.kind)
			require.Equal(t, device, relay.device)
			require.Len(t, job.History, 2)
			require.Empty(t, job.ProjectID)
			require.Len(t, messages.completed, 1)
			saved := <-messages.completed
			require.Equal(t, job.ID, saved.ID)
			require.Equal(t, job.SessionID, saved.SessionID)
			require.Equal(t, "local", saved.ExecutionContext.WorkspaceTarget)
			require.True(t, saved.IsCompleted)
			require.Contains(t, response.Body.String(), job.ID)
			require.Contains(t, response.Body.String(), `"response_type":"complete"`)
			if offline {
				require.Contains(t, saved.Content, "did not run on that device")
				require.Contains(t, response.Body.String(), `"stage":"workspace_execution"`)
				require.Empty(t, saved.AgentSteps)
			} else {
				require.Equal(t, "Saved on the selected device.", saved.Content)
				require.Contains(t, response.Body.String(), saved.Content)
				require.Equal(t, "write_file", saved.AgentSteps[0].ToolCalls[0].Name)
			}
		})
	}
}

func TestWorkspaceTargetIsSnapshottedAtSend(t *testing.T) {
	stored := uuid.NewString()
	selected := uuid.NewString()
	session := &types.Session{ExecutionTarget: "local", ExecutionDeviceID: stored}
	request := &CreateKnowledgeQARequest{Query: "List files", ExecutionTarget: "cloud", ExecutionDeviceID: selected}
	target, err := resolveWorkspaceExecution(workspaceWebContext(t.Context()), session, request)
	require.NoError(t, err)
	require.Equal(t, workspaceExecution{kind: "cloud", deviceID: selected}, *target)
	request.ExecutionTarget, request.ExecutionDeviceID = "ordinary", ""
	target, err = resolveWorkspaceExecution(workspaceWebContext(t.Context()), session, request)
	require.NoError(t, err)
	require.Nil(t, target)
	request.ExecutionTarget, request.ExecutionDeviceID = "local", selected
	target, err = resolveWorkspaceExecution(t.Context(), session, request)
	require.Error(t, err)
	require.Nil(t, target)
	target, err = resolveWorkspaceExecution(workspaceWebContext(t.Context()), &types.Session{},
		&CreateKnowledgeQARequest{Query: "List files", LegacyDesktopDeviceID: stored})
	require.ErrorContains(t, err, "This message was not run")
	require.Nil(t, target)
}
