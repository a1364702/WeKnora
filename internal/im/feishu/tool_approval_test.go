package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	"github.com/stretchr/testify/require"
)

type approvalTestTransport func(*http.Request) (*http.Response, error)

func (transport approvalTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestSendToolApprovalCard(t *testing.T) {
	useTestHTTPClient(t)
	fake := &fakeOpenPlatform{}
	redirect := false
	httpClient.Transport = approvalTestTransport(func(request *http.Request) (*http.Response, error) {
		require.Equal(t, feishuOpenBaseURL, request.URL.Scheme+"://"+request.URL.Host)
		require.Equal(t, http.MethodPost, request.Method)
		recorder := httptest.NewRecorder()
		if redirect {
			http.Redirect(recorder, request, "https://other.example/messages", http.StatusTemporaryRedirect)
		} else {
			fake.handler().ServeHTTP(recorder, request)
		}
		return recorder.Result(), nil
	})
	card := im.ToolApprovalCard{
		ID:      "a1b2c3d4",
		Title:   `**Tool** <at id=all></at>`,
		Details: "  {\"argument\":\"[literal](https://example.com)\"}\nnext line\n",
	}
	for _, test := range []struct {
		region  Region
		enabled bool
	}{
		{region: RegionFeishu},
		{region: RegionLark, enabled: true},
		{region: Region{Platform: im.PlatformFeishu, OpenBaseURL: "https://proxy.example"}, enabled: true},
	} {
		adapter, err := NewAdapter(test.region, "cli_app", "secret", "", "", "")
		require.NoError(t, err)
		adapter.toolApprovalCardsEnabled = test.enabled
		require.Error(t, adapter.SendToolApprovalCard(t.Context(), "ou_alice", card))
	}

	adapter, err := NewAdapter(RegionFeishu, "cli_app", "secret", "", "", "")
	require.NoError(t, err)
	adapter.toolApprovalCardsEnabled = true
	require.Error(t, adapter.SendToolApprovalCard(t.Context(), "oc_group", card))
	require.Empty(t, fake.paths)
	require.NoError(t, adapter.SendToolApprovalCard(t.Context(), "ou_alice", card))

	require.Equal(t, []string{"/open-apis/auth/v3/tenant_access_token/internal", "/open-apis/im/v1/messages"}, fake.paths)
	require.Equal(t, "receive_id_type=open_id", fake.sendQuery)
	require.Equal(t, "ou_alice", fake.sendBody["receive_id"])
	require.Equal(t, "interactive", fake.sendBody["msg_type"])
	raw, ok := fake.sendBody["content"].(string)
	require.True(t, ok, "content must be a JSON string")
	var wireCard struct {
		Schema string
		Config map[string]bool
		Body   struct {
			Elements []struct {
				Tag       string
				Text      map[string]string
				Behaviors []struct {
					Type  string
					Value map[string]string
				}
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &wireCard))
	require.Equal(t, "2.0", wireCard.Schema)
	require.Equal(t, map[string]bool{"enable_forward": false, "update_multi": true}, wireCard.Config)
	elements := wireCard.Body.Elements
	require.Len(t, elements, 4)
	require.Equal(t, map[string]string{"tag": "plain_text", "content": card.Title}, elements[0].Text)
	require.Equal(t, map[string]string{"tag": "plain_text", "content": card.Details}, elements[1].Text)
	for index, action := range []string{approveToolAction, denyToolAction} {
		button := elements[index+2]
		require.Equal(t, "button", button.Tag)
		require.Equal(t, []string{"同意", "拒绝"}[index], button.Text["content"])
		require.Len(t, button.Behaviors, 1)
		require.Equal(t, "callback", button.Behaviors[0].Type)
		require.Equal(t, map[string]string{"action": action, "approval_id": card.ID}, button.Behaviors[0].Value)
	}

	redirect = true
	require.Error(t, adapter.SendToolApprovalCard(t.Context(), "ou_alice", card))
}

func TestToolApprovalCardActionDispatcher(t *testing.T) {
	const approveEvent = `{"operator":{"open_id":"ou_alice","user_id":"ou_other"},"action":{"tag":"button","value":{"action":"approve_tool","approval_id":"a1b2c3d4","recipient_id":"ou_other"}}}`
	for _, test := range []struct {
		name, event, origin, status   string
		region                        Region
		wantCall, approved, noService bool
		resolveErr                    error
	}{
		{name: "approve", event: approveEvent, wantCall: true, approved: true, status: "已收到同意决定，执行结果以助手后续回复为准。"},
		{name: "deny", event: strings.Replace(approveEvent, "approve_tool", "deny_tool", 1), wantCall: true, status: "已拒绝本次操作，不会执行。"},
		{name: "resolver error", event: approveEvent, wantCall: true, approved: true, resolveErr: errors.New("private failure")},
		{name: "no resolver", event: approveEvent, noService: true},
		{name: "proxy", event: approveEvent, origin: "https://proxy.example"},
		{name: "Lark", event: approveEvent, region: RegionLark},
		{name: "no OpenID", event: strings.Replace(approveEvent, `"ou_alice"`, `""`, 1)},
		{name: "wrong tag", event: strings.Replace(approveEvent, `"button"`, `"select_static"`, 1)},
		{name: "numeric ID", event: strings.Replace(approveEvent, `"a1b2c3d4"`, `123`, 1)},
		{name: "unknown decision", event: strings.Replace(approveEvent, "approve_tool", "maybe_tool", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			replay := false
			resolve := func(ctx context.Context, recipientID, approvalID string, approved bool) error {
				calls++
				require.Equal(t, t.Context(), ctx)
				require.Equal(t, "ou_alice", recipientID)
				require.Equal(t, "a1b2c3d4", approvalID)
				if replay {
					require.NotEqual(t, test.approved, approved)
					return errors.New("already resolved")
				}
				require.Equal(t, test.approved, approved)
				return test.resolveErr
			}
			if test.noService {
				resolve = nil
			}
			region := test.region
			if region.Platform == "" {
				region = RegionFeishu
			}
			client := NewLongConnClient(region, "cli_app", "secret", test.origin, nil, nil, nil, resolve)
			dispatcher := client.newEventDispatcher(nil, nil, resolve)
			payload := `{"schema":"2.0","header":{"event_type":"card.action.trigger","app_id":"cli_app"},"event":` + test.event + `}`
			response, err := dispatcher.Do(t.Context(), []byte(payload))
			require.NoError(t, err)
			result, ok := response.(*callback.CardActionTriggerResponse)
			require.True(t, ok)
			require.NotNil(t, result.Toast)
			if test.wantCall {
				require.Equal(t, 1, calls)
			} else {
				require.Zero(t, calls)
			}
			if test.wantCall && test.resolveErr == nil {
				require.Equal(t, "success", result.Toast.Type)
				require.Equal(t, "已收到审批决定", result.Toast.Content)
				require.NotNil(t, result.Card)
				raw, err := json.Marshal(result.Card)
				require.NoError(t, err)
				require.JSONEq(t, `{"type":"raw","data":{
					"schema":"2.0","config":{"enable_forward":false,"update_multi":true},
					"body":{"elements":[{"tag":"div","text":{"tag":"plain_text","content":"`+test.status+`"}}]}
				}}`, string(raw))

				replay = true
				action, opposite := approveToolAction, denyToolAction
				if !test.approved {
					action, opposite = opposite, action
				}
				response, err = dispatcher.Do(t.Context(), []byte(strings.Replace(payload, action, opposite, 1)))
				require.NoError(t, err)
				repeated := response.(*callback.CardActionTriggerResponse)
				require.Equal(t, 2, calls)
				require.Equal(t, "error", repeated.Toast.Type)
				require.Nil(t, repeated.Card)
			} else {
				require.Equal(t, "error", result.Toast.Type)
				require.NotContains(t, result.Toast.Content, "private failure")
				require.Nil(t, result.Card)
			}
		})
	}
}
