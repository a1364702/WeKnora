package realtime

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/centrifugal/centrifuge"
	"github.com/centrifugal/protocol"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	realtimev1 "github.com/Tencent/WeKnora/internal/gen/weknora/realtime/v1"
)

func TestPublishAccountEvents(t *testing.T) {
	cleaner := &realtimeCleaner{}
	node, err := NewNode(realtimeUsers{}, nil, cleaner)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleaner.shutdown()) })
	ws := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(ws.Close)

	first := dialAccount(t, ws.URL, "valid")
	second := dialAccount(t, ws.URL, "valid")
	for _, conn := range []*websocket.Conn{first, second} {
		_, _, err := conn.ReadMessage()
		require.NoError(t, err)
	}

	publisher := NewPublisher(node)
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
