package im

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/stretchr/testify/require"
)

func TestPersonalBindingRequiresNewPrivateText(t *testing.T) {
	service := &Service{accounts: imaccount.NewStore(nil)}
	channel := &IMChannel{
		TenantID: 7, Enabled: true, Platform: string(PlatformFeishu), Mode: "websocket", BotIdentity: "feishu:app",
	}
	message := IncomingMessage{
		Platform: PlatformFeishu, MessageType: MessageTypeText, ChatType: ChatTypeDirect,
		VerifiedFeishuPrivate: true, VerifiedBotIdentity: channel.BotIdentity,
		UserID: "ou_user", MessageID: "om_new", ThreadID: "om_new",
		Content: "/im-bind short-code",
	}
	for _, test := range []struct {
		name   string
		change func(*IncomingMessage)
		want   string
	}{
		{name: "synthetic thread ID", want: "验证码无效"},
		{name: "platform relation", change: func(msg *IncomingMessage) { msg.HasOriginalMessageRelation = true }},
		{name: "quote", change: func(msg *IncomingMessage) { msg.Quote = &QuotedMessage{MessageID: "om_quoted"} }},
		{name: "audio", change: func(msg *IncomingMessage) { msg.MessageType = MessageTypeAudio }},
		{name: "group", change: func(msg *IncomingMessage) { msg.ChatType = ChatTypeGroup }},
	} {
		t.Run(test.name, func(t *testing.T) {
			msg := message
			want := test.want
			if test.change != nil {
				test.change(&msg)
				want = "以新文字消息发送"
			}
			adapter := &stopTestAdapter{}
			_, _, handled := service.preparePersonalAccountTurn(t.Context(), channel, &msg, adapter)
			require.True(t, handled)
			require.Len(t, adapter.replies, 1)
			require.Contains(t, adapter.replies[0], want)
		})
	}
}
