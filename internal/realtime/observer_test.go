package realtime

import (
	"context"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/centrifugal/centrifuge"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/event"
	commonv1 "github.com/Tencent/WeKnora/internal/gen/weknora/common/v1"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type observerMemberships struct {
	interfaces.TenantMemberService
	suspended atomic.Bool // 在保持连接期间模拟撤权。
}

func (m *observerMemberships) GetMembership(
	_ context.Context, user string, tenant uint64,
) (*types.TenantMember, error) {
	if user != "alice" || tenant > 2 || m.suspended.Load() {
		return nil, nil
	}
	return &types.TenantMember{Status: types.TenantMemberStatusActive, Role: types.TenantRoleViewer}, nil
}

func TestResourceObserverCurrentTenantOnly(t *testing.T) {
	members := &observerMemberships{}
	cleaner := &realtimeCleaner{}
	node, err := NewNode(realtimeUsers{}, members, cleaner)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleaner.shutdown()) })
	ws := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(ws.Close)
	bus := event.NewEventBus()
	source := event.ResourceSource{
		Created: "test.created",
		Updated: "test.updated",
		Deleted: "test.deleted",
		Resolve: func(ctx context.Context, e event.Event) (event.ResourceChange, bool, error) {
			change := e.Data.(event.ResourceChange)
			return change, change.ID != "private", ctx.Err()
		},
	}
	RegisterResourceObserver(bus, NewPublisher(node), members, source)
	_, _, err = dialAccountTenant(t, ws.URL, "valid", "3").ReadMessage()
	require.True(t, websocket.IsCloseError(err, int(centrifuge.DisconnectPermissionDenied.Code)))
	first := dialAccountTenant(t, ws.URL, "valid", "1")
	second := dialAccountTenant(t, ws.URL, "valid", "2")
	for _, conn := range []*websocket.Conn{first, second} {
		_, _, err := conn.ReadMessage()
		require.NoError(t, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	row := Resource{Type: "test", ID: "private", TenantID: 1, OwnerID: "alice", Version: 1}
	emit := func(action event.EventType, fields ...string) {
		bus.EmitAfterCommit(ctx, event.Event{
			Type: action,
			Data: event.ResourceChange{Resource: row, Fields: fields},
		})
	}
	emit(source.Created)
	row.ID, row.TenantID = "missing-tenant", 0
	emit(source.Created)
	row.ID, row.TenantID = "suspended", 1
	members.suspended.Store(true)
	emit(source.Created)
	members.suspended.Store(false)

	// 受限变化不能进入任一连接，已提交的变化不受请求取消影响。
	row.ID = "s1"
	emit(source.Created)
	checkChange(t, readChannelEvent(t, first, "account:alice:tenant:1"),
		row, commonv1.ResourceAction_RESOURCE_ACTION_CREATED)

	row.ID, row.TenantID, row.Version = "s2", 2, 3
	emit(source.Updated, "title")
	checkChange(t, readChannelEvent(t, second, "account:alice:tenant:2"),
		row, commonv1.ResourceAction_RESOURCE_ACTION_UPDATED, "title")

	row.ID, row.TenantID, row.Version = "s1", 1, 2
	emit(source.Deleted)
	checkChange(t, readChannelEvent(t, first, "account:alice:tenant:1"),
		row, commonv1.ResourceAction_RESOURCE_ACTION_DELETED)
}
