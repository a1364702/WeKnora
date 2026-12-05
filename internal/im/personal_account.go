package im

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *Service) Accounts() *imaccount.Store { return s.accounts }

func verifiedPersonalSender(channel *IMChannel, msg *IncomingMessage) (imaccount.Sender, bool) {
	if !channel.Enabled || channel.Platform != string(PlatformFeishu) || channel.Mode != "websocket" || msg.Platform != PlatformFeishu ||
		msg.ChatType != ChatTypeDirect || !msg.VerifiedFeishuPrivate || msg.UserID == "" || msg.MessageID == "" ||
		msg.VerifiedBotIdentity == "" || msg.VerifiedBotIdentity != channel.BotIdentity {
		return imaccount.Sender{}, false
	}
	return imaccount.Sender{TenantID: channel.TenantID, ChannelID: channel.ID, Platform: channel.Platform, BotIdentity: msg.VerifiedBotIdentity, SenderID: msg.UserID}, true
}

func (s *Service) preparePersonalAccountTurn(ctx context.Context, tenant *types.Tenant, channel *IMChannel, msg *IncomingMessage, adapter Adapter) (context.Context, *IncomingMessage, bool) {
	parts := strings.Fields(msg.Content)
	command, arg := "", ""
	if len(parts) > 0 {
		command = parts[0]
	}
	if len(parts) == 2 {
		arg = parts[1]
	}
	isCommand := command == "/im-bind" || command == "/todo-bind" || command == "/im-confirm" || command == "/im-cancel"
	reply := func(ctx context.Context, content string) error {
		return adapter.SendReply(ctx, msg, &ReplyMessage{Content: content, IsFinal: true})
	}
	send := func(content string) {
		if err := reply(ctx, content); err != nil {
			logger.Warnf(ctx, "[IM] Could not send personal account reply")
		}
	}
	sender, safe := verifiedPersonalSender(channel, msg)
	if !safe || s.accounts == nil || (isCommand && (msg.MessageType != MessageTypeText || msg.Quote != nil)) {
		if isCommand {
			send("个人账号指令只能通过飞书长连接机器人的私聊，以新文字消息发送。")
		}
		return ctx, msg, isCommand
	}
	if command == "/todo-bind" {
		send("旧的待办绑定已停用。请在 WeKnora 的 IM 集成中打开此渠道，重新关联个人账号。")
		return ctx, msg, true
	}
	if command == "/im-bind" {
		if err := s.accounts.Consume(ctx, sender, arg); err != nil {
			send("账号未关联：验证码无效、已过期，或已关联其他账号。请在 WeKnora 的 IM 集成中打开此渠道，重新生成验证码。")
		} else {
			send("已关联 WeKnora 账号。现在可以在私聊中使用此智能体已启用的个人工具。")
		}
		return ctx, msg, true
	}
	linkedCtx, owner, err := s.accounts.Authorize(ctx, sender)
	if err != nil || owner == "" {
		if isCommand {
			send("请先在 WeKnora 的 IM 集成中打开当前飞书渠道，绑定你的账号。")
		}
		return ctx, msg, isCommand
	}
	preview := func(ctx context.Context, code, summary string) error {
		summary = strings.NewReplacer("`", "\\u0060", "\u202a", "", "\u202b", "", "\u202d", "", "\u202e", "", "\u202c", "", "\u2066", "", "\u2067", "", "\u2068", "", "\u2069", "").Replace(summary)
		return reply(ctx, "个人操作（尚未执行）\n"+summary+"\n请在 5 分钟内发送以下指令确认：\n/im-confirm "+code+"\n或发送以下指令取消：\n/im-cancel "+code)
	}
	ctx = imaccount.WithConfirmations(linkedCtx, &s.confirmations, channel.AgentID, preview)
	if isCommand {
		confirm := command == "/im-confirm"
		err := s.confirmations.Resolve(ctx, arg, confirm, func(name string) bool {
			current, err := s.GetChannelByIDAndTenant(channel.ID, channel.TenantID)
			if err != nil || !current.Enabled || current.BotIdentity != sender.BotIdentity || current.AgentID == "" || current.AgentID != channel.AgentID ||
				tenant.AssistantConfig.EffectiveAccessLevel(types.AssistantAccessConfirm) == types.AssistantAccessReadOnly {
				return false
			}
			agent, err := s.agentService.GetAgentByID(ctx, current.AgentID)
			return err == nil && agent != nil && agent.TenantID == channel.TenantID &&
				agent.Config.AgentMode == types.AgentModeSmartReasoning && agent.Config.AccessLevel != types.AssistantAccessReadOnly &&
				slices.Contains(agent.Config.AllowedTools, name)
		})
		switch {
		case err == nil && confirm:
			send("操作已完成。")
		case err == nil:
			send("已取消，未执行操作。")
		case errors.Is(err, personaltodo.ErrConflict) || errors.Is(err, personaltodo.ErrNotFound):
			send("数据已变化，本次未执行。请重新提出修改。")
		default:
			send("未执行操作：确认无效、已过期，或者当前智能体没有写权限。")
		}
		return ctx, msg, true
	}
	sessionMsg := *msg
	sessionOwner := fmt.Sprintf("personal_im:%x", sha256.Sum256([]byte(sender.ChannelID+"\x00"+sender.BotIdentity+"\x00"+sender.SenderID+"\x00"+owner)))
	sessionMsg.ChatID = fmt.Sprintf("personal:%x", sha256.Sum256([]byte(sessionOwner+"\x00"+msg.ChatID)))
	ctx = types.WithPersonalIMSessionOwner(ctx, sessionOwner)
	return ctx, &sessionMsg, false
}
