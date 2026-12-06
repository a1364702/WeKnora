package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type personalTodoStub struct {
	listFilter personaltodo.ListFilter
	ctx        context.Context
	creates    []personaltodo.CreateInput
	update     personaltodo.UpdateInput
	updatedID  string
	updateErr  error
	deletedID  string
	deletedRev int64
	deleteErr  error
}

func (stub *personalTodoStub) List(ctx context.Context, filter personaltodo.ListFilter) ([]personaltodo.Todo, error) {
	stub.ctx, stub.listFilter = ctx, filter
	return []personaltodo.Todo{{ID: "one", Title: "Review", Notes: "long notes", Revision: 3}}, nil
}

func (stub *personalTodoStub) Get(ctx context.Context, id string) (*personaltodo.Todo, error) {
	stub.ctx = ctx
	return &personaltodo.Todo{ID: id, Title: "Review", Notes: "long notes", Revision: 3}, nil
}

func (stub *personalTodoStub) Create(ctx context.Context, input personaltodo.CreateInput) (*personaltodo.Todo, error) {
	stub.ctx = ctx
	stub.creates = append(stub.creates, input)
	return &personaltodo.Todo{ID: "one", Title: *input.Title, Revision: 1}, nil
}

func (stub *personalTodoStub) Update(ctx context.Context, id string, input personaltodo.UpdateInput) (*personaltodo.Todo, error) {
	stub.ctx, stub.updatedID, stub.update = ctx, id, input
	return &personaltodo.Todo{ID: id, Revision: input.Revision + 1}, stub.updateErr
}

func (stub *personalTodoStub) Delete(ctx context.Context, id string, revision int64) error {
	stub.ctx, stub.deletedID, stub.deletedRev = ctx, id, revision
	return stub.deleteErr
}

func personalTodoWebContext(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	return types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
}

func TestPersonalTodoToolReadScopeAndTimezone(t *testing.T) {
	stub := &personalTodoStub{}
	available := NewPersonalTodoTools(stub, types.AssistantAccessReadOnly, nil)
	require.Len(t, available, 2)
	list, get := available[0], available[1]
	ctx := personalTodoWebContext(t.Context())
	for _, scoped := range []context.Context{
		t.Context(),
		types.WithPrincipalAuthSource(ctx, types.AuthSourceInternal),
		types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "bob"}),
		types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"}),
		types.WithExecutionTenant(ctx, 8),
		collaboration.WithBinding(ctx, &collaboration.Binding{Child: &collaboration.Work{}}),
	} {
		result, err := list.Execute(scoped, json.RawMessage(`{}`))
		require.NoError(t, err)
		require.False(t, result.Success)
	}
	for _, args := range []string{`{"view":"today"}`, `{"timezone":"Local"}`, `{"user_id":"bob"}`} {
		result, err := list.Execute(ctx, json.RawMessage(args))
		require.NoError(t, err)
		require.False(t, result.Success)
	}
	require.Nil(t, stub.ctx, "disallowed calls must not reach storage")

	result, err := list.Execute(ctx, json.RawMessage(`{"view":"today","timezone":"Asia/Shanghai","offset":4,"limit":1}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, personaltodo.ListFilter{View: "today", Timezone: "Asia/Shanghai", Limit: 1, Offset: 4}, stub.listFilter)
	var output struct {
		LocalNow   time.Time `json:"local_now"`
		NextOffset int       `json:"next_offset"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.Output), &output))
	_, offset := output.LocalNow.Zone()
	require.Equal(t, 8*60*60, offset)
	require.Equal(t, 5, output.NextOffset)
	require.NotContains(t, result.Output, "long notes")

	result, err = get.Execute(ctx, json.RawMessage(`{"id":"one"}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Contains(t, result.Output, `"revision":3`)
	require.Contains(t, result.Output, "long notes")
}

func TestPersonalTodoToolAutoWritePreservesReplayKeyAndReminder(t *testing.T) {
	stub := &personalTodoStub{}
	gate := &fakeApprover{}
	available := NewPersonalTodoTools(stub, types.AssistantAccessAutoWrite, gate)
	require.Len(t, available, 5)
	for _, tool := range available {
		require.True(t, json.Valid(tool.Parameters()), tool.Name())
	}
	parent := personalTodoWebContext(t.Context())
	meta := &ToolExecContext{
		SessionID: "session", AssistantMessageID: "turn", ToolCallID: "call-1", UserID: "web_user:alice",
		Mode: types.RunModeUnattended,
	}
	ctx := WithToolExecContext(parent, meta)
	create, update := available[2], available[3]
	args := json.RawMessage(`{"title":"Review","remind_at":"2026-12-06T10:00:00+08:00","remind_via_im":true}`)
	result, err := create.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, "Review", *stub.creates[0].Title)
	require.True(t, *stub.creates[0].RemindViaIM)

	result, err = create.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.NotEmpty(t, stub.creates[0].IdempotencyKey)
	require.Equal(t, stub.creates[0].IdempotencyKey, stub.creates[1].IdempotencyKey)

	nextCall := *meta
	nextCall.ToolCallID = "call-2"
	result, err = create.Execute(WithToolExecContext(parent, &nextCall), args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.NotEqual(t, stub.creates[0].IdempotencyKey, stub.creates[2].IdempotencyKey)

	result, err = update.Execute(ctx, json.RawMessage(`{"id":"one","status":"completed"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, stub.updatedID)
	stub.updateErr = personaltodo.ErrConflict
	result, err = update.Execute(ctx, json.RawMessage(`{"id":"one","status":"completed","revision":3}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "reload")
	require.Equal(t, "one", stub.updatedID)
	require.Equal(t, int64(3), stub.update.Revision)
	require.Equal(t, "completed", *stub.update.Status)
	stub.updateErr = nil
	argsWithIM := json.RawMessage(`{"id":"one","status":"completed","revision":3,"remind_via_im":false}`)
	result, err = update.Execute(ctx, argsWithIM)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Contains(t, result.Output, `"revision":4`)
	require.NotNil(t, stub.update.RemindViaIM)
	require.False(t, *stub.update.RemindViaIM)

	cancelled, cancel := context.WithCancel(parent)
	cancel()
	_, err = create.Execute(WithToolExecContext(cancelled, meta), args)
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, stub.creates, 3)
	require.Empty(t, gate.requests)
}

func TestPersonalTodoToolConfirmRequiresApprovalForWrites(t *testing.T) {
	for _, tc := range []struct {
		index int
		name  string
		args  json.RawMessage
	}{
		{2, ToolPersonalTodoCreate, json.RawMessage(`{"title":"Review"}`)},
		{3, ToolPersonalTodoUpdate, json.RawMessage(`{"id":"one","status":"completed","revision":3}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &personalTodoStub{}
			gate := &fakeApprover{onRequest: func() {
				require.Nil(t, stub.ctx, "no write before approval")
			}}
			tool := NewPersonalTodoTools(stub, types.AssistantAccessConfirm, gate)[tc.index]
			meta := &ToolExecContext{
				SessionID: "session", AssistantMessageID: "turn", ToolCallID: "call",
				UserID: "web_user:alice", EventBus: event.NewEventBus(), Mode: types.RunModeUnattended,
			}
			ctx := WithToolExecContext(personalTodoWebContext(t.Context()), meta)
			result, err := tool.Execute(ctx, tc.args)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Contains(t, result.Error, "cannot be shown here")
			require.Empty(t, gate.requests)
			require.Nil(t, stub.ctx)

			meta.Mode = types.RunModeAttended
			gate.decision = approval.Decision{Reason: "declined"}
			result, err = tool.Execute(ctx, tc.args)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Nil(t, stub.ctx)
			require.Len(t, gate.requests, 1)
			require.Equal(t, tc.name, gate.requests[0].RegisteredToolName)
			require.Equal(t, tc.args, gate.requests[0].Args)
			require.Equal(t, operations.RiskWrite, gate.requests[0].GrantRisk)

			gate.decision = approval.Decision{
				Suspended: &types.PromptSuspension{PromptID: "p1", Kind: types.AgentPromptKindToolApproval},
			}
			result, err = tool.Execute(ctx, tc.args)
			require.NoError(t, err)
			require.Equal(t, gate.decision.Suspended, result.Suspend)
			require.Nil(t, stub.ctx)

			meta.Answered = &types.AgentPrompt{ID: "p1", Kind: types.AgentPromptKindToolApproval}
			gate.decision = approval.Decision{Approved: true, PendingID: "p1"}
			result, err = tool.Execute(ctx, tc.args)
			require.NoError(t, err)
			require.True(t, result.Success, result.Error)
			require.NotNil(t, stub.ctx)
			require.Len(t, gate.requests, 2, "resume must not open another prompt")
			require.Equal(t, []string{"p1"}, gate.executed)
		})
	}
}

func TestPersonalTodoToolDeleteRequiresApprovalEvenWithAutoWrite(t *testing.T) {
	stub := &personalTodoStub{}
	gate := &fakeApprover{}
	available := NewPersonalTodoTools(stub, types.AssistantAccessAutoWrite, gate)
	tool := available[len(available)-1]
	require.Equal(t, ToolPersonalTodoDelete, tool.Name())
	ctx := personalTodoWebContext(t.Context())
	meta := &ToolExecContext{EventBus: event.NewEventBus(), Mode: types.RunModeAttended}
	id := "0742d777-c524-48bc-9784-561ea4559050"
	args := json.RawMessage(`{"id":"` + id + `","revision":3}`)
	result, err := tool.Execute(WithToolExecContext(t.Context(), meta), args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, gate.requests, "an unauthorized identity must not raise a prompt")
	require.Empty(t, stub.deletedID)

	result, err = tool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, stub.deletedID)
	require.Empty(t, gate.requests)

	ctx = WithToolExecContext(ctx, meta)
	result, err = tool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, stub.deletedID)
	require.Len(t, gate.requests, 1)
	require.Equal(t, operations.RiskDestructive, gate.requests[0].GrantRisk)
	require.Empty(t, gate.requests[0].Grant)

	gate.decision = approval.Decision{Approved: true}
	result, err = tool.Execute(ctx, json.RawMessage(`{"id":"`+id+`"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Empty(t, stub.deletedID)

	stub.deleteErr = personaltodo.ErrConflict
	result, err = tool.Execute(ctx, args)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "reload")
	require.Equal(t, id, stub.deletedID)
	require.EqualValues(t, 3, stub.deletedRev)

	stub.deleteErr = nil
	result, err = tool.Execute(ctx, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.JSONEq(t, `{"id":"`+id+`","deleted":true}`, result.Output)
}
