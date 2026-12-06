package im

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

type ToolApprovalCard struct{ ID, Title, Details string }

type ToolApprovalCardSender interface {
	SendToolApprovalCard(context.Context, string, ToolApprovalCard) error
}

type ToolApprovalCardResolver func(context.Context, string, string, bool) error

type toolApprovalCardResolverKey struct{}

func ToolApprovalCardResolverFromContext(ctx context.Context) ToolApprovalCardResolver {
	resolver, _ := ctx.Value(toolApprovalCardResolverKey{}).(ToolApprovalCardResolver)
	return resolver
}

type imApprovalTurnKey struct{}

type imApprovalTurn struct {
	channel *IMChannel
	msg     *IncomingMessage
	adapter Adapter
}

type imApproval struct {
	turn      imApprovalTurn
	ctx       context.Context
	agent     *types.CustomAgent
	deadline  time.Time
	pendingID string
	principal string
	sessionID string
}

var errIMApproval = errors.New("IM approval is no longer available or does not belong to this sender")

// WithVerifiedWebhook marks a message only after the adapter verifies the callback.
func WithVerifiedWebhook(ctx context.Context, channel *IMChannel) context.Context {
	return context.WithValue(ctx, verifiedIMChannelKey{}, channel)
}

type verifiedIMChannelKey struct{}

func sameApprovalChannel(left, right *IMChannel) bool {
	return left != nil && right != nil && left.Enabled && right.Enabled && left.ID == right.ID &&
		left.TenantID == right.TenantID && left.Platform == right.Platform && left.Mode == right.Mode &&
		left.BotIdentity == right.BotIdentity && left.AgentID == right.AgentID && left.UpdatedAt.Equal(right.UpdatedAt)
}

func canUseIMApproval(ctx context.Context, channel *IMChannel, msg *IncomingMessage) bool {
	if channel == nil || msg == nil || msg.ChatType != ChatTypeDirect || msg.UserID == "" ||
		msg.MessageID == "" || string(msg.Platform) != channel.Platform {
		return false
	}
	verified, _ := ctx.Value(verifiedIMChannelKey{}).(*IMChannel)
	if !sameApprovalChannel(verified, channel) {
		return false
	}
	if msg.Platform == PlatformFeishu && ResolveMode(channel, "websocket") == "websocket" {
		_, ok := verifiedPersonalSender(channel, msg)
		return ok
	}
	return msg.VerifiedPrivateChat
}

func (s *Service) bindToolApprovals(ctx context.Context, bus *event.EventBus, sessionID string, agent *types.CustomAgent, useAgent bool) (types.RunMode, func()) {
	turn, ok := ctx.Value(imApprovalTurnKey{}).(imApprovalTurn)
	principal, authenticated := types.PrincipalFromContext(ctx)
	if !ok || !authenticated || principal.Type != types.PrincipalIMUser || !useAgent || agent == nil || s.toolApproval == nil {
		return types.RunModeUnattended, func() {}
	}
	var lock sync.Mutex
	closed := false
	pending := make(map[string]struct{})
	remove := func(id string) {
		lock.Lock()
		defer lock.Unlock()
		if _, ok := pending[id]; ok {
			s.pendingApprovals.Delete(id)
			delete(pending, id)
		}
	}
	bus.On(event.EventToolApprovalRequired, func(sendCtx context.Context, evt event.Event) error {
		data, valid := evt.Data.(event.ToolApprovalRequiredData)
		if !valid || data.PendingID == "" || data.TenantID != turn.channel.TenantID || data.SessionID != sessionID || data.Suspendable || data.Host != nil {
			return errIMApproval
		}
		card, err := s.newToolApprovalCard(ctx, data)
		if err != nil {
			return err
		}
		lock.Lock()
		if closed || ctx.Err() != nil {
			lock.Unlock()
			return errIMApproval
		}
		pending[card.ID] = struct{}{}
		s.pendingApprovals.Store(card.ID, &imApproval{
			turn: turn, ctx: ctx, agent: agent, pendingID: data.PendingID,
			principal: principal.StorageID(), sessionID: sessionID,
			deadline: time.Now().Add(time.Duration(max(1, data.TimeoutSeconds)) * time.Second),
		})
		lock.Unlock()

		sendCtx, cancel := context.WithTimeout(sendCtx, 15*time.Second)
		defer cancel()
		if sender, capable := turn.adapter.(ToolApprovalCardSender); capable {
			if err := sender.SendToolApprovalCard(sendCtx, turn.msg.UserID, card); err == nil {
				return nil
			}
		}
		if err := turn.adapter.SendReply(sendCtx, turn.msg, &ReplyMessage{IsFinal: true, Content: fmt.Sprintf(
			"%s\n%s\n\n请在当前私聊 %d 秒内发送下列一条指令（同意／拒绝）：\n/im-approve %s\n/im-deny %s",
			card.Title, card.Details, data.TimeoutSeconds, card.ID, card.ID)}); err != nil {
			remove(card.ID)
			return errors.New("could not deliver IM approval")
		}
		return nil
	})
	bus.On(event.EventToolApprovalResolved, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.ToolApprovalResolvedData)
		if ok {
			lock.Lock()
			for id := range pending {
				if value, ok := s.pendingApprovals.Load(id); ok && value.(*imApproval).pendingID == data.PendingID {
					s.pendingApprovals.Delete(id)
					delete(pending, id)
				}
			}
			lock.Unlock()
		}
		return nil
	})
	return types.RunModeIMApproval, func() {
		lock.Lock()
		defer lock.Unlock()
		closed = true
		for id := range pending {
			s.pendingApprovals.Delete(id)
		}
		clear(pending)
	}
}

func (s *Service) newToolApprovalCard(ctx context.Context, data event.ToolApprovalRequiredData) (ToolApprovalCard, error) {
	name := data.RegisteredToolName
	args := data.ArgsJSON
	if args == "" {
		args = "{}"
	}
	if !json.Valid([]byte(args)) || len(args) > 2400 || len(name) > 160 {
		return ToolApprovalCard{}, errors.New("tool arguments are too large to display safely in IM; use web chat")
	}
	if data.ServiceID != "" {
		return ToolApprovalCard{}, errors.New("this approval must be reviewed in web chat because its external tool arguments may contain credentials")
	}
	switch name {
	case tools.ToolPersonalTodoCreate, tools.ToolPersonalTodoUpdate, tools.ToolPersonalTodoDelete:
		return s.newTodoApprovalCard(ctx, name, args)
	}
	description := data.Description
	if len(description) > 400 {
		description = ""
	}
	details, _ := types.RedactSensitive(fmt.Sprintf("工具：%s\n%s\n参数：%s", name, description, args))
	return ToolApprovalCard{ID: uuid.NewString(), Title: "请确认工具操作", Details: details}, nil
}

func (s *Service) newTodoApprovalCard(ctx context.Context, name, args string) (ToolApprovalCard, error) {
	var input struct {
		ID string `json:"id"`
		personaltodo.UpdateInput
	}
	if err := json.Unmarshal([]byte(args), &input); err != nil {
		return ToolApprovalCard{}, errIMApproval
	}
	var title, notes string
	if name != tools.ToolPersonalTodoCreate {
		todo, err := personaltodo.NewService(s.db).Get(ctx, input.ID)
		if err != nil || todo.Revision != input.Revision {
			return ToolApprovalCard{}, errors.New("could not preview the current todo; reload it before retrying")
		}
		title, notes = todo.Title, todo.Notes
	}
	if name != tools.ToolPersonalTodoDelete && input.Title != nil {
		title = strings.TrimSpace(*input.Title)
	}
	if title == "" {
		return ToolApprovalCard{}, errors.New("todo title is required to preview this operation")
	}
	if name != tools.ToolPersonalTodoDelete && input.Notes != nil {
		notes = *input.Notes
	}
	details := []string{notes}
	if name == tools.ToolPersonalTodoDelete {
		details = append(details, "操作：永久删除此待办")
	} else {
		if name == tools.ToolPersonalTodoUpdate {
			details = append(details, "操作：修改此待办")
			if input.Notes != nil && notes == "" {
				details = append(details, "备注：清除")
			}
		}
		for _, field := range []struct {
			label string
			value *string
		}{{"截止日期", input.DueDate}, {"提醒时间", input.RemindAt}, {"来源", input.SourceURL}} {
			if field.value != nil {
				value := *field.value
				if value == "" {
					value = "清除"
				}
				details = append(details, field.label+"："+value)
			}
		}
		if input.Status != nil {
			status := map[string]string{personaltodo.Pending: "未完成", personaltodo.Completed: "已完成"}[*input.Status]
			if status == "" {
				return ToolApprovalCard{}, errIMApproval
			}
			details = append(details, "状态："+status)
		}
	}
	title, _ = types.RedactSensitive(title)
	body, _ := types.RedactSensitive(strings.TrimSpace(strings.Join(details, "\n")))
	return ToolApprovalCard{ID: uuid.NewString(), Title: title, Details: body}, nil
}

func (s *Service) resolveToolApproval(ctx context.Context, channel *IMChannel, senderID, chatID, id string, approved, card bool) error {
	value, ok := s.pendingApprovals.Load(id)
	if !ok || s.toolApproval == nil {
		return errIMApproval
	}
	pending := value.(*imApproval)
	if pending.ctx.Err() != nil || !time.Now().Before(pending.deadline) || !sameApprovalChannel(channel, pending.turn.channel) ||
		senderID != pending.turn.msg.UserID || (!card && chatID != pending.turn.msg.ChatID) {
		return errIMApproval
	}
	current, err := s.GetChannelByIDAndTenant(channel.ID, channel.TenantID)
	if err != nil || !sameApprovalChannel(current, channel) {
		return errIMApproval
	}
	if approved {
		tenant, err := s.tenantService.GetTenantByID(ctx, channel.TenantID)
		if err != nil || tenant == nil || tenant.AssistantConfig.EffectiveAccessLevel(types.AssistantAccessConfirm) == types.AssistantAccessReadOnly {
			return errIMApproval
		}
		agent, err := s.agentService.GetAgentByID(pending.ctx, current.AgentID)
		if err != nil || agent == nil || agent.ID != pending.agent.ID || agent.TenantID != pending.agent.TenantID || agent.Config.AccessLevel == types.AssistantAccessReadOnly || !agent.UpdatedAt.Equal(pending.agent.UpdatedAt) {
			return errIMApproval
		}
		if imaccount.HasLinkedAccount(pending.ctx) {
			if _, _, err := imaccount.PersonalOwner(pending.ctx); err != nil {
				return errIMApproval
			}
		}
	}
	if err := s.toolApproval.Resolve(ctx, approval.ResolveRequest{
		TenantID: channel.TenantID, UserID: pending.principal, SessionID: pending.sessionID,
		PendingID: pending.pendingID, Decision: approval.Decision{Approved: approved},
	}); err != nil {
		return errIMApproval
	}
	s.pendingApprovals.Delete(id)
	return nil
}

func (s *Service) handleToolApprovalReply(ctx context.Context, channel *IMChannel, msg *IncomingMessage, adapter Adapter) bool {
	parts := strings.Fields(msg.Content)
	if len(parts) == 0 || (parts[0] != "/im-approve" && parts[0] != "/im-deny") {
		return false
	}
	if !canUseIMApproval(ctx, channel, msg) {
		return true
	}
	reply := "审批无效、已处理或已过期。"
	if len(parts) == 2 && msg.MessageType == MessageTypeText && msg.Quote == nil && !msg.HasOriginalMessageRelation &&
		s.resolveToolApproval(ctx, channel, msg.UserID, msg.ChatID, parts[1], parts[0] == "/im-approve", false) == nil {
		reply = "已收到审批决定。"
	}
	_ = adapter.SendReply(ctx, msg, &ReplyMessage{Content: reply, IsFinal: true})
	return true
}
