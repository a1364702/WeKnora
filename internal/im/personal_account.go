package im

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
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

func (s *Service) preparePersonalAccountTurn(ctx context.Context, channel *IMChannel, msg *IncomingMessage, adapter Adapter) (context.Context, *IncomingMessage, bool) {
	parts := strings.Fields(msg.Content)
	command, arg := "", ""
	if len(parts) > 0 {
		command = parts[0]
	}
	if len(parts) == 2 {
		arg = parts[1]
	}
	isCommand := command == "/im-bind" || command == "/todo-bind"
	send := func(content string) {
		if err := adapter.SendReply(ctx, msg, &ReplyMessage{Content: content, IsFinal: true}); err != nil {
			logger.Warnf(ctx, "[IM] Could not send personal account reply")
		}
	}
	sender, safe := verifiedPersonalSender(channel, msg)
	// 只允许在新文字消息中消费验证码，不能把引用或话题回复当成绑定指令。
	if !safe || s.accounts == nil ||
		(isCommand && (msg.MessageType != MessageTypeText || msg.Quote != nil || msg.HasOriginalMessageRelation)) {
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
		return ctx, msg, false
	}
	sessionMsg := *msg
	sessionOwner := fmt.Sprintf("personal_im:%x", sha256.Sum256([]byte(sender.ChannelID+"\x00"+sender.BotIdentity+"\x00"+sender.SenderID+"\x00"+owner)))
	sessionMsg.ChatID = fmt.Sprintf("personal:%x", sha256.Sum256([]byte(sessionOwner+"\x00"+msg.ChatID)))
	ctx = types.WithPersonalIMSessionOwner(linkedCtx, sessionOwner)
	return ctx, &sessionMsg, false
}
