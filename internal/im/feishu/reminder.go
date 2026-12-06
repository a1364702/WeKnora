package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

const (
	confirmReminderAction = "confirm_reminder"
	reminderConfirmedText = "已确认收到，不再向当前账号重发此提醒。"
)

// SendAccountReminder 向已绑定账号发送私聊提醒卡，返回用于后续更新该卡的飞书消息 ID。
func (a *Adapter) SendAccountReminder(
	ctx context.Context, recipientID, deliveryID, reminderID, title, details string,
) (string, error) {
	if !validReminderRecipient(recipientID) {
		return "", fmt.Errorf("invalid Feishu reminder recipient")
	}
	if strings.TrimSpace(deliveryID) == "" || !validReminderID(reminderID) {
		return "", fmt.Errorf("invalid Feishu reminder or delivery ID")
	}

	content, err := json.Marshal(reminderCard(title, details, reminderID))
	if err != nil {
		return "", fmt.Errorf("encode reminder card: %w", err)
	}
	accessToken, err := a.getTenantAccessToken(ctx)
	if err != nil {
		return "", fmt.Errorf("%s reminder card: get tenant access token: %w", a.region.Label, err)
	}

	url := a.api("/open-apis/im/v1/messages?receive_id_type=open_id")
	result, err := a.requestFeishuMessage(ctx, http.MethodPost, accessToken, url, map[string]any{
		"receive_id": recipientID,
		"msg_type":   "interactive",
		"content":    string(content),
		"uuid":       deliveryID,
	})
	if err != nil {
		return "", fmt.Errorf("%s send reminder card: %w", a.region.Label, err)
	}
	if result.Code != 0 {
		return "", fmt.Errorf("%s send reminder card: API code %d", a.region.Label, result.Code)
	}

	if !validReminderMessageID(result.Data.MessageID) {
		return "", fmt.Errorf("missing or invalid Feishu reminder message ID")
	}
	return result.Data.MessageID, nil
}

// MarkAccountReminderConfirmed 将已发出的卡片改为已确认状态，不再显示待办详情和确认按钮。
func (a *Adapter) MarkAccountReminderConfirmed(ctx context.Context, messageID string) error {
	if !validReminderMessageID(messageID) {
		return fmt.Errorf("invalid Feishu reminder message ID")
	}

	content, err := json.Marshal(reminderCard(reminderConfirmedText, "", ""))
	if err != nil {
		return fmt.Errorf("encode confirmed reminder card: %w", err)
	}
	accessToken, err := a.getTenantAccessToken(ctx)
	if err != nil {
		return fmt.Errorf("%s update reminder card: get tenant access token: %w", a.region.Label, err)
	}

	url := a.api("/open-apis/im/v1/messages/%s", messageID)
	result, err := a.requestFeishuMessage(ctx, http.MethodPatch, accessToken, url, map[string]any{
		"content": string(content),
	})
	// 消息已被撤回时，无需再修改卡片。
	if result.Code == 230011 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s update reminder card: %w", a.region.Label, err)
	}
	if result.Code != 0 {
		return fmt.Errorf("%s reminder update error: code=%d", a.region.Label, result.Code)
	}
	return nil
}

func validReminderMessageID(messageID string) bool {
	return len(messageID) > len("om_") && len(messageID) <= 255 &&
		strings.HasPrefix(messageID, "om_") && feishuSafePathParam(messageID)
}

// reminderCard 用纯文本渲染用户输入，避免标题或备注被解释为卡片标记。
func reminderCard(title, details, reminderID string) map[string]any {
	plainText := func(text string) map[string]string {
		return map[string]string{"tag": "plain_text", "content": text}
	}
	elements := []map[string]any{{
		"tag":  "div",
		"text": plainText(title),
	}}

	if reminderID != "" {
		if strings.TrimSpace(details) == "" {
			details = "这条提醒正在等待确认。"
		}

		elements = []map[string]any{{
			"tag":      "collapsible_panel",
			"expanded": false,
			"header": map[string]any{
				"title": plainText(title),
				"icon": map[string]string{
					"tag":   "standard_icon",
					"token": "down-small-ccm_outlined",
					"size":  "16px 16px",
				},
			},
			"elements": []map[string]any{
				{"tag": "div", "text": plainText(details)},
				{
					"tag":  "button",
					"type": "primary",
					"text": plainText("确认收到"),
					"behaviors": []map[string]any{{
						"type": "callback",
						"value": map[string]string{
							"action":      confirmReminderAction,
							"reminder_id": reminderID,
						},
					}},
				},
			},
		}}
	}

	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{"enable_forward": false, "update_multi": true},
		"body":   map[string]any{"elements": elements},
	}
}

func validReminderRecipient(recipientID string) bool {
	return len(recipientID) > len("ou_") && strings.HasPrefix(recipientID, "ou_") && feishuSafePathParam(recipientID)
}

func validReminderID(reminderID string) bool {
	return reminderID != "" && strings.TrimSpace(reminderID) == reminderID
}

// reminderCardActionHandler 只处理提醒回执，不处理待办工具的操作审批。
func reminderCardActionHandler(confirm im.AccountReminderConfirmer) func(
	context.Context, *callback.CardActionTriggerEvent,
) (*callback.CardActionTriggerResponse, error) {
	return func(
		ctx context.Context, event *callback.CardActionTriggerEvent,
	) (*callback.CardActionTriggerResponse, error) {
		if event == nil || event.Event == nil || event.Event.Action == nil || event.Event.Operator == nil {
			return reminderActionToast("error", "无效的待办确认请求"), nil
		}

		action := event.Event.Action
		kind, _ := action.Value["action"].(string)
		if action.Tag != "button" || kind != confirmReminderAction {
			return reminderActionToast("error", "无效的待办确认请求"), nil
		}

		// 收件人取自飞书回调的操作者，而不是按钮自带的值。
		reminderID, idOK := action.Value["reminder_id"].(string)
		recipientID := event.Event.Operator.OpenID
		if !idOK || !validReminderID(reminderID) || !validReminderRecipient(recipientID) {
			return reminderActionToast("error", "无效的待办确认请求"), nil
		}

		if confirm == nil {
			return reminderActionToast("error", "待办确认服务暂不可用"), nil
		}

		confirmed, err := confirm(ctx, recipientID, reminderID)
		if err != nil {
			logger.Errorf(ctx, "[IM] Feishu reminder confirmation failed: %v", err)
			return reminderActionToast("error", "确认失败，请稍后重试"), nil
		}
		if !confirmed {
			return reminderActionToast("warning", "该提醒已失效，或不属于当前账号"), nil
		}

		response := reminderActionToast("success", "已确认收到")
		response.Card = &callback.Card{
			Type: "raw",
			Data: reminderCard(reminderConfirmedText, "", ""),
		}
		return response, nil
	}
}

func reminderActionToast(kind, content string) *callback.CardActionTriggerResponse {
	return &callback.CardActionTriggerResponse{
		Toast: &callback.Toast{
			Type:    kind,
			Content: content,
		},
	}
}
