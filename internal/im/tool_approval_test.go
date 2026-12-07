package im

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type approvalTextAdapter struct {
	lifecycleTestAdapter
	replies chan approvalTextReply
}

type approvalTextReply struct {
	target  *IncomingMessage
	content string
}

func (adapter *approvalTextAdapter) SendReply(ctx context.Context, target *IncomingMessage, reply *ReplyMessage) error {
	select {
	case adapter.replies <- approvalTextReply{target: target, content: reply.Content}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestTodoApprovalCardShowsTodoInsteadOfToolParameters(t *testing.T) {
	const todoID = "0742d777-c524-48bc-9784-561ea4559050"
	db := newLifecycleTestDB(t)
	require.NoError(t, db.AutoMigrate(&personaltodo.Todo{}))
	require.NoError(t, db.Create(&personaltodo.Todo{
		ID: todoID, OwnerUserID: "alice", Title: "Review release", Notes: "Keep these notes", Revision: 3,
	}).Error)
	svc := &Service{db: db}
	ctx := types.WithPrincipalAuthSource(t.Context(), types.AuthSourceWeb)
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 42, UserID: "alice"})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
	for _, test := range []struct {
		name, tool, args, title, details string
	}{
		{"create", tools.ToolPersonalTodoCreate, `{"title":" R2Beat ","notes":"First line\nSecond line","due_date":"2026-12-07"}`, "R2Beat", "First line\nSecond line\n截止日期：2026-12-07"},
		{"edit", tools.ToolPersonalTodoUpdate, `{"id":"` + todoID + `","revision":3,"title":"Renamed","notes":"","status":"completed"}`, "Renamed", "操作：修改此待办\n备注：清除\n状态：已完成"},
		{"delete", tools.ToolPersonalTodoDelete, `{"id":"` + todoID + `","revision":3}`, "Review release", "Keep these notes\n操作：永久删除此待办"},
	} {
		t.Run(test.name, func(t *testing.T) {
			card, err := svc.newToolApprovalCard(ctx, event.ToolApprovalRequiredData{RegisteredToolName: test.tool, ArgsJSON: test.args})
			require.NoError(t, err)
			require.NotEmpty(t, card.ID)
			require.Equal(t, test.title, card.Title)
			require.Equal(t, test.details, card.Details)
		})
	}
	data := event.ToolApprovalRequiredData{
		RegisteredToolName: tools.ToolPersonalTodoDelete, ArgsJSON: `{"id":"` + todoID + `","revision":2}`,
	}
	_, err := svc.newToolApprovalCard(ctx, data)
	require.Error(t, err)
	data.ArgsJSON = `{"id":"` + todoID + `","revision":3}`
	other := types.WithCaller(ctx, types.Caller{TenantID: 42, UserID: "bob"})
	other = types.WithPrincipal(other, types.Principal{Type: types.PrincipalWebUser, ID: "bob"})
	_, err = svc.newToolApprovalCard(other, data)
	require.Error(t, err)

	card, err := svc.newToolApprovalCard(ctx, event.ToolApprovalRequiredData{RegisteredToolName: "other_tool", ArgsJSON: `{"key":"example"}`})
	require.NoError(t, err)
	require.Equal(t, "请确认工具操作", card.Title)
	require.Contains(t, card.Details, "other_tool")
}

func TestIMApprovalUsesPrivateChannelAndRealGate(t *testing.T) {
	for _, approved := range []bool{true, false} {
		name := map[bool]string{true: "approve", false: "deny"}[approved]
		t.Run(name, func(t *testing.T) {
			db := newLifecycleTestDB(t)
			agent := &types.CustomAgent{ID: "agent", TenantID: 42}
			svc := &Service{db: db, toolApproval: approval.NewGate(nil, nil, nil),
				agentService: &stubIMAgentService{agent: agent}, tenantService: &fileIngestionTenantService{}}
			channel := &IMChannel{ID: "channel", AgentID: agent.ID, TenantID: agent.TenantID, Platform: string(PlatformTelegram), Enabled: true}
			require.NoError(t, db.Create(channel).Error)
			channel, err := svc.GetChannelByIDAndTenant(channel.ID, channel.TenantID)
			require.NoError(t, err)
			incoming := &IncomingMessage{Platform: PlatformTelegram, UserID: "sender", ChatID: "chat", MessageID: "msg", ChatType: ChatTypeDirect, VerifiedPrivateChat: true}
			adapter := &approvalTextAdapter{replies: make(chan approvalTextReply, 2)}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			verified := WithVerifiedWebhook(ctx, channel)
			require.True(t, canUseIMApproval(verified, channel, incoming))
			require.False(t, canUseIMApproval(ctx, channel, incoming))
			group := *incoming
			group.ChatType = ChatTypeGroup
			require.False(t, canUseIMApproval(verified, channel, &group))
			ctx = withIMIdentity(verified, channel, incoming)
			ctx = context.WithValue(ctx, imApprovalTurnKey{}, imApprovalTurn{channel: channel, msg: incoming, adapter: adapter})
			bus := event.NewEventBus()
			mode, cleanup := svc.bindToolApprovals(ctx, bus, "session", agent, true)
			defer cleanup()
			require.Equal(t, types.RunModeIMApproval, mode)
			ctx = types.WithRunMode(ctx, mode)
			principal, _ := types.PrincipalFromContext(ctx)
			result := make(chan approval.Decision, 1)
			failures := make(chan error, 1)
			go func() {
				decision, err := svc.toolApproval.RequestBuiltinApproval(ctx, approval.PendingRequest{
					TenantID: channel.TenantID, UserID: principal.StorageID(), SessionID: "session", EventBus: bus,
					RegisteredToolName: "personal_todo_create", Args: json.RawMessage(`{"title":"Review release"}`),
				})
				failures <- err
				result <- decision
			}()
			var id string
			select {
			case reply := <-adapter.replies:
				require.Equal(t, incoming, reply.target)
				require.Contains(t, reply.content, "Review release")
				for _, line := range strings.Split(reply.content, "\n") {
					if suffix, ok := strings.CutPrefix(line, "/im-approve "); ok {
						id = suffix
					}
				}
			case <-ctx.Done():
				t.Fatal("approval was not sent")
			}
			require.NotEmpty(t, id)
			require.ErrorIs(t, svc.resolveToolApproval(ctx, channel, "other", incoming.ChatID, id, true, false), errIMApproval)
			require.ErrorIs(t, svc.resolveToolApproval(ctx, channel, incoming.UserID, "other", id, true, false), errIMApproval)
			otherChannel := *channel
			otherChannel.ID = "other"
			require.ErrorIs(t, svc.resolveToolApproval(ctx, &otherChannel, incoming.UserID, incoming.ChatID, id, true, false), errIMApproval)
			response := *incoming
			response.MessageID = "approval-command"
			response.MessageType = MessageTypeText
			response.Content = "/im-" + name + " " + id
			require.True(t, svc.handleToolApprovalReply(ctx, channel, &response, adapter))
			require.Equal(t, approvalTextReply{target: &response, content: "已收到审批决定。"}, <-adapter.replies)
			require.NoError(t, <-failures)
			require.Equal(t, approved, (<-result).Approved)
			require.ErrorIs(t, svc.resolveToolApproval(ctx, channel, incoming.UserID, incoming.ChatID, id, true, false), errIMApproval)
		})
	}
}
