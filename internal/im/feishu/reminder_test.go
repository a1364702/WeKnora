package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"github.com/stretchr/testify/require"
)

func TestAccountReminderSendsInteractivePrivateMessage(t *testing.T) {
	useTestHTTPClient(t)
	fake := &fakeOpenPlatform{}
	server := httptest.NewServer(fake.handler())
	defer server.Close()
	adapter, err := NewAdapter(testRegion(server.URL), "cli_app", "secret", "", "", "")
	require.NoError(t, err)

	for _, invalid := range []struct{ recipient, delivery, reminder string }{
		{"oc_group", "delivery-id", "reminder-id"},
		{"ou_", "delivery-id", "reminder-id"},
		{"ou_alice", "", "reminder-id"},
		{"ou_alice", "delivery-id", " "},
	} {
		if _, err := adapter.SendAccountReminder(
			t.Context(), invalid.recipient, invalid.delivery, invalid.reminder, "todo", "",
		); err == nil {
			t.Fatalf("accepted invalid reminder: %+v", invalid)
		}
	}

	const text = "待办：**报告** <at id=all></at> [link](https://example.com)\n\"原始标题\""
	const details = "备注：<at id=all></at>\n详细内容"
	messageID, err := adapter.SendAccountReminder(t.Context(), "ou_alice", "delivery-id", "reminder-id", text, details)
	require.NoError(t, err)
	require.Equal(t, "om_sent", messageID)

	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Equal(t, []string{
		"/open-apis/auth/v3/tenant_access_token/internal",
		"/open-apis/im/v1/messages",
	}, fake.paths)
	require.Equal(t, "receive_id_type=open_id", fake.sendQuery)
	require.Equal(t, "ou_alice", fake.sendBody["receive_id"])
	require.Equal(t, "delivery-id", fake.sendBody["uuid"])
	require.Equal(t, "interactive", fake.sendBody["msg_type"])

	type plainText struct{ Tag, Content string }
	type element struct {
		Tag       string
		Text      plainText
		Expanded  *bool
		Header    struct{ Title plainText }
		Elements  []element
		Behaviors []struct {
			Type  string
			Value map[string]string
		}
	}
	var card struct {
		Schema string
		Body   struct{ Elements []element }
	}
	raw, ok := fake.sendBody["content"].(string)
	require.True(t, ok, "content must be a JSON string")
	require.NoError(t, json.Unmarshal([]byte(raw), &card))
	require.Equal(t, "2.0", card.Schema)
	require.Len(t, card.Body.Elements, 1)

	panel := card.Body.Elements[0]
	require.Equal(t, "collapsible_panel", panel.Tag)
	require.NotNil(t, panel.Expanded)
	require.False(t, *panel.Expanded)
	require.Equal(t, plainText{Tag: "plain_text", Content: text}, panel.Header.Title)
	require.Len(t, panel.Elements, 2)
	require.Empty(t, panel.Behaviors)

	message, button := panel.Elements[0], panel.Elements[1]
	require.Equal(t, "div", message.Tag)
	require.Equal(t, plainText{Tag: "plain_text", Content: details}, message.Text)
	require.Equal(t, "button", button.Tag)
	require.Equal(t, plainText{Tag: "plain_text", Content: "确认收到"}, button.Text)
	require.Len(t, button.Behaviors, 1)

	behavior := button.Behaviors[0]
	require.Equal(t, "callback", behavior.Type)
	require.Equal(t, map[string]string{
		"action":      confirmReminderAction,
		"reminder_id": "reminder-id",
	}, behavior.Value)
}

func TestMarkAccountReminderConfirmedUpdatesSentCard(t *testing.T) {
	useTestHTTPClient(t)
	patches := make(chan map[string]string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = writer.Write([]byte(`{"code":0,"tenant_access_token":"test-token","expire":7200}`))
			return
		}
		if request.URL.Path != "/open-apis/im/v1/messages/om_sent" || request.Method != http.MethodPatch ||
			request.Header.Get("Authorization") != "Bearer test-token" {
			http.NotFound(writer, request)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(writer, "invalid payload", http.StatusBadRequest)
			return
		}
		patches <- body
		_, _ = writer.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	adapter, err := NewAdapter(testRegion(server.URL), "cli_app", "secret", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.MarkAccountReminderConfirmed(t.Context(), "om_sent"); err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	select {
	case body = <-patches:
	default:
		t.Fatal("未收到更新提醒卡片的 PATCH 请求")
	}
	if !strings.Contains(body["content"], `"update_multi":true`) ||
		!strings.Contains(body["content"], reminderConfirmedText) ||
		strings.Contains(body["content"], `"tag":"button"`) {
		t.Fatalf("wrong confirmation update: %v", body)
	}
}

func TestReminderCardActionDispatcher(t *testing.T) {
	const validAction = `{"tag":"button","value":{"action":"confirm_reminder","reminder_id":"reminder-id"}}`
	const validOperator = `{"open_id":"ou_alice","user_id":"other"}`
	const validEvent = `{"operator":` + validOperator + `,"action":` + validAction + `}`
	for _, test := range []struct {
		name, event, wantToast              string
		confirmed, missingHandler, wantCall bool
		confirmErr                          error
	}{
		{name: "confirmed", event: validEvent, wantToast: "success", confirmed: true, wantCall: true},
		{name: "not confirmed", event: validEvent, wantToast: "warning", wantCall: true},
		{
			name: "service error", event: validEvent, wantToast: "error", wantCall: true,
			confirmErr: errors.New("internal failure"),
		},
		{name: "nil service", event: validEvent, wantToast: "error", missingHandler: true},
		{name: "custom origin", event: validEvent, wantToast: "error"},
		{
			name: "other operator", wantToast: "success", confirmed: true, wantCall: true,
			event: strings.Replace(validEvent, `"reminder_id":"reminder-id"`,
				`"reminder_id":"reminder-id","recipient_id":"ou_other"`, 1),
		},
		{name: "nil event", event: `null`, wantToast: "error"},
		{name: "missing operator", event: `{"action":` + validAction + `}`, wantToast: "error"},
		{
			name: "missing open id", wantToast: "error",
			event: `{"operator":{"user_id":"ou_alice"},"action":` + validAction + `}`,
		},
		{
			name: "invalid open id", wantToast: "error",
			event: `{"operator":{"open_id":"oc_group"},"action":` + validAction + `}`,
		},
		{name: "missing action", event: `{"operator":` + validOperator + `}`, wantToast: "error"},
		{name: "wrong tag", event: strings.Replace(validEvent, `"button"`, `"select_static"`, 1), wantToast: "error"},
		{
			name: "wrong action", event: strings.Replace(validEvent, `"confirm_reminder"`, `"other"`, 1),
			wantToast: "error",
		},
		{name: "numeric action", event: strings.Replace(validEvent, `"confirm_reminder"`, `42`, 1), wantToast: "error"},
		{name: "numeric reminder", event: strings.Replace(validEvent, `"reminder-id"`, `42`, 1), wantToast: "error"},
		{name: "empty reminder", event: strings.Replace(validEvent, `"reminder-id"`, `" "`, 1), wantToast: "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			confirm := func(ctx context.Context, recipientID, reminderID string) (bool, error) {
				calls++
				if recipientID != "ou_alice" || reminderID != "reminder-id" || ctx != t.Context() {
					t.Fatalf("wrong confirmer arguments: %q %q", recipientID, reminderID)
				}
				return test.confirmed, test.confirmErr
			}
			if test.missingHandler {
				confirm = nil
			}

			endpoint := ""
			if test.name == "custom origin" {
				endpoint = "https://feishu-proxy.example"
			}
			client := NewLongConnClient(RegionFeishu, "cli_app", "secret", endpoint, nil, nil, confirm)
			dispatcher := client.newEventDispatcher(nil, confirm)
			payload := `{"schema":"2.0","header":{"event_type":"card.action.trigger","app_id":"cli_app"},"event":` +
				test.event + `}`
			response, err := dispatcher.Do(t.Context(), []byte(payload))
			require.NoError(t, err)

			result, ok := response.(*callback.CardActionTriggerResponse)
			require.True(t, ok, "unexpected callback response type %T", response)
			require.NotNil(t, result)
			require.NotNil(t, result.Toast)
			require.Equal(t, test.wantToast, result.Toast.Type)
			require.NotEmpty(t, result.Toast.Content)
			if test.wantCall {
				require.Equal(t, 1, calls)
			} else {
				require.Zero(t, calls)
			}

			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "internal failure")
			require.Contains(t, string(encoded), `"toast"`)

			if !test.confirmed {
				require.Nil(t, result.Card)
				return
			}
			require.NotNil(t, result.Card)
			require.Equal(t, "raw", result.Card.Type)
			require.Contains(t, string(encoded), `"schema":"2.0"`)
			require.Contains(t, string(encoded), "不再向当前账号重发")
			require.NotContains(t, string(encoded), `"tag":"button"`)
		})
	}
}
