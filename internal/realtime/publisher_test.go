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

	commonv1 "github.com/Tencent/WeKnora/internal/gen/weknora/common/v1"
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
	resource := Resource{OwnerID: "alice", Type: "session", ID: "s7"}
	// 先发给其他账号，两个当前连接收到的第一帧都应是自己的创建通知。
	require.NoError(t, publisher.Publish(ctx, Target{AccountID: "bob"}, &realtimev1.AccessChanged{}))
	require.NoError(t, publisher.Created(ctx, resource))
	created := readAccountEvent(t, first)
	require.True(t, proto.Equal(created, readAccountEvent(t, second)))
	checkChange(t, created, resource, commonv1.ResourceAction_RESOURCE_ACTION_CREATED)

	resource.Version = 9007199254740993
	require.NoError(t, publisher.Updated(ctx, resource, "title"))
	updated := readAccountEvent(t, first)
	require.NotEqual(t, created.EventId, updated.EventId)
	checkChange(t, updated, resource, commonv1.ResourceAction_RESOURCE_ACTION_UPDATED, "title")

	resource.Version++
	require.NoError(t, publisher.Deleted(ctx, resource))
	checkChange(t, readAccountEvent(t, first), resource, commonv1.ResourceAction_RESOURCE_ACTION_DELETED)

	require.NoError(t, publisher.Publish(ctx, Target{AccountID: "alice"}, &realtimev1.AccessChanged{}))
	require.NoError(t, readAccountEvent(t, first).Payload.UnmarshalTo(&realtimev1.AccessChanged{}))
}

func readAccountEvent(t *testing.T, conn *websocket.Conn) *realtimev1.Event {
	t.Helper()
	return readChannelEvent(t, conn, "account:alice")
}

func readChannelEvent(t *testing.T, conn *websocket.Conn, channel string) *realtimev1.Event {
	t.Helper()
	kind, data, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, websocket.BinaryMessage, kind)
	reply, err := protocol.NewProtobufReplyDecoder(data).Decode()
	require.NoError(t, err)
	require.Equal(t, channel, reply.GetPush().GetChannel())
	event := new(realtimev1.Event)
	require.NoError(t, proto.Unmarshal(reply.GetPush().GetPub().GetData(), event))
	require.NotEmpty(t, event.EventId)
	require.NoError(t, event.OccurredAt.CheckValid())
	require.NotNil(t, event.Payload)
	return event
}

func checkChange(t *testing.T, event *realtimev1.Event, resource Resource, action commonv1.ResourceAction, fields ...string) {
	t.Helper()
	change := new(commonv1.ResourceChanged)
	require.NoError(t, event.Payload.UnmarshalTo(change))
	require.Equal(t, resource.Type, change.ResourceType)
	require.Equal(t, resource.ID, change.GetResource().GetId())
	require.Equal(t, resource.Version, change.GetResource().GetVersion())
	require.Equal(t, action, change.Action)
	require.Equal(t, fields, change.ChangedFields)
}

func TestRejectInvalidPublication(t *testing.T) {
	p := &Publisher{}
	ctx := t.Context()
	target := Target{AccountID: "alice"}
	require.Error(t, p.Publish(ctx, Target{}, &realtimev1.AccessChanged{}))
	require.Error(t, p.Publish(ctx, target, nil))
	require.Error(t, p.Publish(ctx, target, (*realtimev1.AccessChanged)(nil)))
	require.Error(t, p.Updated(ctx, Resource{OwnerID: "alice", Type: "session", ID: "s7", Version: -1}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, p.Publish(cancelled, target, &realtimev1.AccessChanged{}), context.Canceled)
}
