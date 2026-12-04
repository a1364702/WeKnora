package im

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
)

func feishuTodoSender(channel *IMChannel, msg *IncomingMessage) (personaltodo.FeishuSender, bool) {
	if channel.Platform != string(PlatformFeishu) || channel.Mode != "websocket" || msg.Platform != PlatformFeishu ||
		msg.ChatType != ChatTypeDirect || !msg.VerifiedFeishuPrivate || msg.UserID == "" || msg.MessageID == "" {
		return personaltodo.FeishuSender{}, false
	}
	return personaltodo.FeishuSender{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: msg.UserID}, true
}

func (s *Service) prepareFeishuTodoTurn(ctx context.Context, tenant *types.Tenant, channel *IMChannel, msg *IncomingMessage, adapter Adapter) (context.Context, *IncomingMessage, bool) {
	parts := strings.Fields(msg.Content)
	command, arg := "", ""
	if len(parts) > 0 {
		command = parts[0]
	}
	if len(parts) == 2 {
		arg = parts[1]
	}
	isCommand := command == "/todo-bind" || command == "/todo-confirm" || command == "/todo-cancel"
	reply := func(ctx context.Context, content string) error {
		return adapter.SendReply(ctx, msg, &ReplyMessage{Content: content, IsFinal: true})
	}
	send := func(content string) {
		if err := reply(ctx, content); err != nil {
			logger.Warnf(ctx, "[IM] Could not send Feishu todo reply")
		}
	}
	sender, safe := feishuTodoSender(channel, msg)
	if !safe || s.personalTodos == nil || (isCommand && (msg.MessageType != MessageTypeText || msg.Quote != nil)) {
		if isCommand {
			send("待办指令只能通过飞书长连接机器人的私聊，以新文字消息发送。")
		}
		return ctx, msg, isCommand
	}
	if command == "/todo-bind" {
		if err := s.personalTodos.ConsumeFeishuPairingCode(ctx, sender, strings.TrimSpace(arg)); err != nil {
			send("待办配对未完成：配对码无效、已过期，或该飞书账号已绑定。请在网页待办重新生成配对码。")
		} else {
			send("飞书待办已配对。你可以私聊我，例如：帮我添加待办：整理会议纪要。")
		}
		return ctx, msg, true
	}
	owner, err := s.personalTodos.LookupFeishuOwner(ctx, sender)
	if err != nil || owner == "" {
		if isCommand {
			send("请先在 WeKnora 网页待办页将你的飞书账号配对。")
		}
		return ctx, msg, isCommand
	}
	preview := func(ctx context.Context, code, summary string) error {
		summary = strings.NewReplacer("`", "\\u0060", "\u202a", "", "\u202b", "", "\u202d", "", "\u202e", "", "\u202c", "", "\u2066", "", "\u2067", "", "\u2068", "", "\u2069", "").Replace(summary)
		return reply(ctx, "待办变更（尚未执行）\n"+summary+"\n请在 5 分钟内发送以下指令确认：\n/todo-confirm "+code+"\n或发送以下指令取消：\n/todo-cancel "+code)
	}
	ctx = s.personalTodos.WithFeishuAccess(ctx, sender)
	ctx = personaltodo.WithFeishuTodoTurn(ctx, owner, &s.todoConfirmations, preview)
	if isCommand {
		confirm := command == "/todo-confirm"
		err := s.todoConfirmations.Resolve(ctx, strings.TrimSpace(arg), confirm, func(name string) bool {
			if channel.AgentID == "" || tenant.AssistantConfig.EffectiveAccessLevel(types.AssistantAccessConfirm) == types.AssistantAccessReadOnly {
				return false
			}
			agent, err := s.agentService.GetAgentByID(ctx, channel.AgentID)
			return err == nil && agent != nil && agent.TenantID == channel.TenantID &&
				agent.Config.AgentMode == types.AgentModeSmartReasoning && agent.Config.AccessLevel != types.AssistantAccessReadOnly &&
				slices.Contains(agent.Config.AllowedTools, name)
		})
		switch {
		case err == nil && confirm:
			send("待办已更新。")
		case err == nil:
			send("已取消，未修改待办。")
		case errors.Is(err, personaltodo.ErrConflict) || errors.Is(err, personaltodo.ErrNotFound):
			send("待办已变化，本次未执行。请重新提出修改。")
		default:
			send("未执行待办变更：确认无效、已过期，或者当前智能体没有写权限。")
		}
		return ctx, msg, true
	}
	sessionMsg := *msg
	sessionMsg.ChatID = fmt.Sprintf("todo:%x", sha256.Sum256([]byte(sender.ChannelID+":"+owner)))
	return ctx, &sessionMsg, false
}
