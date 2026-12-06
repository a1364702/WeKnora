package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

const (
	approveToolAction = "approve_tool"
	denyToolAction    = "deny_tool"
)

var _ im.ToolApprovalCardSender = (*Adapter)(nil)

// SendToolApprovalCard 通过官方飞书向用户私聊发送审批卡；不可用时由 IM 核心处理文本回退。
func (a *Adapter) SendToolApprovalCard(ctx context.Context, recipientID string, card im.ToolApprovalCard) error {
	if a.region.Platform != im.PlatformFeishu || !imaccount.IsOfficialFeishuAPIOrigin(a.apiBaseURL) ||
		!a.toolApprovalCardsEnabled {
		return fmt.Errorf("tool approval cards require an official Feishu WebSocket channel with an approval resolver")
	}
	if !validPersonalOpenID(recipientID) || !feishuSafePathParam(card.ID) {
		return fmt.Errorf("invalid Feishu tool approval recipient or ID")
	}

	content, err := json.Marshal(toolApprovalCard(card))
	if err != nil {
		return fmt.Errorf("encode tool approval card: %w", err)
	}
	accessToken, err := a.getTenantAccessToken(ctx)
	if err != nil {
		return fmt.Errorf("Feishu tool approval card: get tenant access token: %w", err)
	}

	// 不跟随重定向，避免 POST 正文中的个人审批详情被转发到其他来源。
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	url := a.api("/open-apis/im/v1/messages?receive_id_type=open_id")
	result, err := requestFeishuMessageWithClient(ctx, &client, http.MethodPost, accessToken, url, map[string]any{
		"receive_id": recipientID,
		"msg_type":   "interactive",
		"content":    string(content),
	})
	if err != nil {
		return fmt.Errorf("Feishu send tool approval card: %w", err)
	}
	if result.Code != 0 {
		return fmt.Errorf("Feishu send tool approval card: API code %d", result.Code)
	}
	if result.Data.MessageID == "" {
		return fmt.Errorf("missing Feishu tool approval message ID")
	}
	return nil
}

func toolApprovalCard(card im.ToolApprovalCard) map[string]any {
	plainText := func(text string) map[string]string {
		return map[string]string{"tag": "plain_text", "content": text}
	}
	button := func(label, style, action string) map[string]any {
		return map[string]any{
			"tag":  "button",
			"type": style,
			"text": plainText(label),
			"behaviors": []map[string]any{{
				"type": "callback",
				"value": map[string]string{
					"action":      action,
					"approval_id": card.ID,
				},
			}},
		}
	}
	elements := []map[string]any{{"tag": "div", "text": plainText(card.Title)}}
	if card.ID != "" {
		if card.Details != "" {
			elements = append(elements, map[string]any{"tag": "div", "text": plainText(card.Details)})
		}
		elements = append(elements,
			button("同意", "primary", approveToolAction),
			button("拒绝", "default", denyToolAction),
		)
	}
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{"enable_forward": false, "update_multi": true},
		"body":   map[string]any{"elements": elements},
	}
}

// personalCardActionHandler 共用长连接回调入口，审批身份只取飞书提供的操作者 OpenID。
func personalCardActionHandler(
	confirmReminder im.AccountReminderConfirmer,
	resolveApproval func(context.Context, string, string, bool) error,
) func(context.Context, *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
	confirm := reminderCardActionHandler(confirmReminder)
	return func(ctx context.Context, event *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
		if event == nil || event.Event == nil || event.Event.Action == nil {
			return confirm(ctx, event)
		}

		action := event.Event.Action
		kind, _ := action.Value["action"].(string)
		if kind != approveToolAction && kind != denyToolAction {
			return confirm(ctx, event)
		}

		approvalID, _ := action.Value["approval_id"].(string)
		operator := event.Event.Operator
		if action.Tag != "button" || operator == nil || !validPersonalOpenID(operator.OpenID) ||
			!feishuSafePathParam(approvalID) {
			return cardActionToast("error", "无效的审批请求"), nil
		}

		// 核心校验审批归属及状态；成功仅表示已接收决定，不表示工具已执行。
		approved := kind == approveToolAction
		if resolveApproval == nil || resolveApproval(ctx, operator.OpenID, approvalID, approved) != nil {
			return cardActionToast("error", "无法提交审批决定"), nil
		}
		status := "已拒绝本次操作，不会执行。"
		if approved {
			status = "已收到同意决定，执行结果以助手后续回复为准。"
		}
		response := cardActionToast("success", "已收到审批决定")
		response.Card = &callback.Card{
			Type: "raw",
			Data: toolApprovalCard(im.ToolApprovalCard{Title: status}),
		}
		return response, nil
	}
}
