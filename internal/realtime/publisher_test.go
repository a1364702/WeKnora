package realtime

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/centrifugal/centrifuge"
	"github.com/centrifugal/protocol"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	realtimev1 "github.com/Tencent/WeKnora/internal/gen/weknora/realtime/v1"
)

func accountPublisher(t *testing.T) (*Publisher, string) {
	t.Helper()
	cleaner := &realtimeCleaner{}
	node, err := NewNode(realtimeUsers{}, nil, cleaner)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleaner.shutdown()) })
	ws := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(ws.Close)
	return NewPublisher(node), ws.URL
}

func TestPublishAccountEvents(t *testing.T) {
	publisher, url := accountPublisher(t)
	first := dialAccount(t, url, "valid")
	second := dialAccount(t, url, "valid")
	for _, conn := range []*websocket.Conn{first, second} {
		_, _, err := conn.ReadMessage()
		require.NoError(t, err)
	}

	ctx := t.Context()
	target := Target{AccountID: "alice"}
	// 任意 Protobuf 消息都应保留原值，其他账号的消息不得出现在当前连接。
	require.NoError(t, publisher.Publish(ctx, Target{AccountID: "bob"}, &realtimev1.AccessChanged{}))
	value := wrapperspb.Int64(9007199254740993)
	require.NoError(t, publisher.Publish(ctx, target, value))
	created := readAccountEvent(t, first)
	require.True(t, proto.Equal(created, readAccountEvent(t, second)))
	var received wrapperspb.Int64Value
	require.NoError(t, created.Payload.UnmarshalTo(&received))
	require.Equal(t, value.Value, received.Value)

	require.NoError(t, publisher.Publish(ctx, target, &realtimev1.AccessChanged{}))
	next := readAccountEvent(t, first)
	require.NotEqual(t, created.EventId, next.EventId)
	require.NoError(t, next.Payload.UnmarshalTo(&realtimev1.AccessChanged{}))
}

func TestHandleDelivery(t *testing.T) {
	publisher, url := accountPublisher(t)
	conn := dialAccount(t, url, "valid")
	_, _, err := conn.ReadMessage()
	require.NoError(t, err)

	target := Target{AccountID: "alice"}
	denied := errors.New("无法核实授权")
	prepare := func(ctx context.Context, id int64) ([]Delivery, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 2*time.Second)

		valid := Delivery{Target: target, Message: wrapperspb.Int64(id)}
		if id == 1 {
			return []Delivery{valid}, denied
		}
		return []Delivery{{Target: target}, valid, {Message: valid.Message}}, nil
	}
	handle := Handle(publisher, prepare)

	// 核权失败时连部分结果也不能发，单条发布失败时则继续投递其余消息。
	require.ErrorIs(t, handle(t.Context(), 1), denied)
	err = handle(t.Context(), 2)
	require.ErrorContains(t, err, "missing event payload")
	require.ErrorContains(t, err, "missing target account")
	var received wrapperspb.Int64Value
	require.NoError(t, readAccountEvent(t, conn).Payload.UnmarshalTo(&received))
	require.Equal(t, int64(2), received.Value)
}

func TestHandleCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	handle := Handle(&Publisher{}, func(context.Context, int) ([]Delivery, error) {
		calls++
		cancel()
		return []Delivery{{Target: Target{AccountID: "alice"}, Message: wrapperspb.Int64(1)}}, nil
	})

	require.ErrorIs(t, handle(ctx, 1), context.Canceled)
	require.ErrorIs(t, handle(ctx, 2), context.Canceled)
	require.Equal(t, 1, calls)
}

func TestInvalidateRejectsInvalidKeyOrVersion(t *testing.T) {
	target := Target{AccountID: "alice"}
	_, err := Invalidate(target, nil, 0)
	require.Error(t, err)
	_, err = Invalidate(target, (*wrapperspb.StringValue)(nil), 1)
	require.Error(t, err)
	_, err = Invalidate(target, wrapperspb.String("key"), -1)
	require.Error(t, err)
}

func readAccountEvent(t *testing.T, conn *websocket.Conn) *realtimev1.Event {
	t.Helper()
	kind, data, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, websocket.BinaryMessage, kind)
	reply, err := protocol.NewProtobufReplyDecoder(data).Decode()
	require.NoError(t, err)
	require.Equal(t, "account:alice", reply.GetPush().GetChannel())
	event := new(realtimev1.Event)
	require.NoError(t, proto.Unmarshal(reply.GetPush().GetPub().GetData(), event))
	require.NotEmpty(t, event.EventId)
	require.NoError(t, event.OccurredAt.CheckValid())
	require.NotNil(t, event.Payload)
	return event
}

func TestRejectInvalidPublication(t *testing.T) {
	p := &Publisher{}
	ctx := t.Context()
	target := Target{AccountID: "alice"}
	require.Error(t, p.Publish(ctx, Target{}, &realtimev1.AccessChanged{}))
	require.Error(t, p.Publish(ctx, target, nil))
	require.Error(t, p.Publish(ctx, target, (*realtimev1.AccessChanged)(nil)))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, p.Publish(cancelled, target, &realtimev1.AccessChanged{}), context.Canceled)
}
