package container

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/centrifugal/centrifuge"
	"github.com/centrifugal/protocol"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/dig"
	"google.golang.org/protobuf/proto"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/event"
	realtimev1 "github.com/Tencent/WeKnora/internal/gen/weknora/realtime/v1"
	sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"
	syncv1 "github.com/Tencent/WeKnora/internal/gen/weknora/sync/v1"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type syncUsers struct {
	interfaces.UserService // 只替代建连时的身份查询，令牌值取测试账号名。
}

func (syncUsers) ValidateToken(_ context.Context, token string) (*types.User, uint64, error) {
	return &types.User{ID: token, IsActive: true}, 1, nil
}

func (syncUsers) GetAccessTokenByValue(_ context.Context, token string) (*types.AuthToken, error) {
	return &types.AuthToken{
		ID: "test", UserID: token, TokenType: "access_token", ExpiresAt: time.Now().Add(time.Hour),
	}, nil
}

type syncMembers struct {
	interfaces.TenantMemberService              // 仅模拟账号对测试租户的读取授权。
	revoked                        atomic.Bool  // 建连后撤销权限，确保投递时重新核实。
	checks                         atomic.Int32 // 仅用于断言同一批次不逐个查询成员。
}

func (m *syncMembers) GetMembership(context.Context, string, uint64) (*types.TenantMember, error) {
	m.checks.Add(1)
	if m.revoked.Load() {
		return nil, nil
	}
	return &types.TenantMember{Status: types.TenantMemberStatusActive, Role: types.TenantRoleViewer}, nil
}

type syncMessages struct {
	interfaces.MessageRepository // 删除测试不涉及会话关联的知识条目。
}

func (syncMessages) GetKnowledgeIDsBySessionIDs(context.Context, []string) ([]string, error) {
	return nil, nil
}

type syncSearchState struct {
	interfaces.WebSearchStateService // 删除测试不依赖临时搜索缓存。
}

func (syncSearchState) DeleteWebSearchTempKBState(context.Context, string) error { return nil }

func TestSyncServiceWebSessionPublication(t *testing.T) {
	c := &appContainer{Container: dig.New()}
	cleaner := &nameCleaner{}
	t.Cleanup(func() { require.Empty(t, cleaner.Cleanup(context.Background())) })
	members := &syncMembers{}
	require.NoError(t, c.Provide(func() interfaces.ResourceCleaner { return cleaner }))
	require.NoError(t, c.Provide(func() interfaces.UserService { return syncUsers{} }))
	require.NoError(t, c.Provide(func() interfaces.TenantMemberService { return members }))
	require.NoError(t, c.Provide(event.NewEventBus))
	require.NoError(t, c.Provide(event.NewEvents))
	registerRealtime(c)
	require.NoError(t, c.bindEvents())
	require.NoError(t, c.bindEvents())

	var events event.Events
	var node *centrifuge.Node
	require.NoError(t, c.Invoke(func(e event.Events, n *centrifuge.Node) { events, node = e, n }))
	server := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(server.Close)
	dialer := websocket.Dialer{Subprotocols: []string{"centrifuge-protobuf"}}
	conn, _, err := dialer.Dial("ws"+server.URL[4:], nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	cmd, err := protocol.NewProtobufCommandEncoder().Encode(&protocol.Command{
		Id: 1, Connect: &protocol.ConnectRequest{Token: "alice", Data: []byte("1")},
	})
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, cmd))
	_, frame, err := conn.ReadMessage()
	require.NoError(t, err)
	reply, err := protocol.NewProtobufReplyDecoder(frame).Decode()
	require.NoError(t, err)
	require.Contains(t, reply.GetConnect().GetSubs(), "account:alice:tenant:1")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Session{}))
	require.NoError(t, db.Exec("CREATE TABLE im_channel_sessions (id TEXT, session_id TEXT, platform TEXT)").Error)
	migration, err := os.ReadFile("../../migrations/sqlite/000067_session_create_requests.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
	// 只装配会话读写和删除路径，模型、检索与沙箱不参与此测试。
	sessions := service.NewSessionService(
		nil, repository.NewSessionRepository(db), syncMessages{},
		nil, nil, nil, nil, nil, nil, nil,
		syncSearchState{}, nil, nil, nil, nil, nil, nil, service.HostSandboxManager{},
		nil, nil, nil, nil, nil, events,
	)
	ctx := context.WithValue(t.Context(), types.UserIDContextKey, "alice")
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)

	// 先发不可见的变化；下一条可读帧必须是本人当前租户的真实创建，不能来自账号级广播。
	other := event.SessionEventData{
		SessionScope: event.SessionScope{
			SessionID: "other", TenantID: 2, OwnerID: "alice", Source: types.AuthSourceWeb,
		},
	}
	events.Session.Created.EmitAfterCommit(ctx, other)
	other.TenantID, other.OwnerID = 1, "bob"
	events.Session.Created.EmitAfterCommit(ctx, other)
	other.TenantID, other.OwnerID = 0, "alice"
	events.Session.Created.EmitAfterCommit(ctx, other)
	other.TenantID, other.Source = 1, types.AuthSourceIM
	events.Session.Created.EmitAfterCommit(ctx, other)
	other.Source, other.Version = types.AuthSourceWeb, -1
	events.Session.Created.EmitAfterCommit(ctx, other)
	members.revoked.Store(true)
	_, err = sessions.CreateSession(ctx, &types.Session{TenantID: 1, UserID: "alice"})
	require.NoError(t, err)
	members.revoked.Store(false)
	// 同一个创建动作的 HTTP 响应可能丢失。重试不得再发创建通知或泄漏改名后的内容。
	create := func(title string) (*types.Session, error) {
		return sessions.CreateSessionOnce(ctx, &types.Session{
			TenantID: 1, UserID: "alice", Title: title,
		}, "a82bb63b-1dac-42ab-a185-17921c4a9c14")
	}
	row, err := create("private")
	require.NoError(t, err)

	// Centrifuge 可能把同批多条通知合并到同一 WebSocket 帧。
	var pending []*protocol.Reply
	readEvent := func(message proto.Message) {
		t.Helper()
		if len(pending) == 0 {
			_, frame, err := conn.ReadMessage()
			require.NoError(t, err)
			decoder := protocol.NewProtobufReplyDecoder(frame)
			for {
				item, err := decoder.Decode()
				if err == io.EOF {
					break
				}
				require.NoError(t, err)
				pending = append(pending, item)
			}
		}
		require.NotEmpty(t, pending)
		reply := pending[0]
		pending = pending[1:]
		require.Equal(t, "account:alice:tenant:1", reply.GetPush().GetChannel())
		var envelope realtimev1.Event
		require.NoError(t, proto.Unmarshal(reply.GetPush().GetPub().GetData(), &envelope))
		require.NoError(t, envelope.Payload.UnmarshalTo(message))
	}
	checkInvalidation := func(id string, version int64) {
		t.Helper()
		var notice syncv1.Invalidation
		readEvent(&notice)
		var key sessionv1.SessionInfoKey
		require.NoError(t, notice.Target.UnmarshalTo(&key))
		require.Equal(t, id, key.SessionId)
		require.Equal(t, version, notice.Version)
	}
	checkDeleted := func(id string, version int64) {
		t.Helper()
		var deleted sessionv1.SessionDeleted
		readEvent(&deleted)
		require.Equal(t, id, deleted.GetKey().GetSessionId())
		require.Equal(t, version, deleted.Version)
	}
	checkInvalidation(row.ID, 1)
	_, err = sessions.UpdateSession(ctx, types.SessionUpdate{
		ID: row.ID, TenantID: 1, Title: &types.Change[string]{Old: "private", New: "renamed"},
	})
	require.NoError(t, err)
	checkInvalidation(row.ID, 2)
	replay, err := create("private")
	require.NoError(t, err)
	require.Equal(t, row.ID, replay.ID)
	require.Equal(t, "private", replay.Title)
	require.Equal(t, int64(1), replay.Version)
	_, err = create("different")
	require.ErrorIs(t, err, apperrors.ErrSessionCreateConflict)
	_, err = sessions.SetSessionPinned(ctx, row.ID, true)
	require.NoError(t, err)
	checkInvalidation(row.ID, 0)
	require.NoError(t, sessions.UpdateSessionLastRequestState(ctx, row.ID, nil))
	checkInvalidation(row.ID, 0)

	// 归属从会话读取，不能沿用调用方提供的范围或越过刚撤销的成员权限。
	run := event.SessionRunEventData{
		SessionScope:       event.SessionScope{SessionID: "wrong", TenantID: 2, OwnerID: "bob"},
		UserMessageID:      "user",
		AssistantMessageID: "assistant",
		Status:             sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING,
		Revision:           7,
	}
	members.revoked.Store(true)
	sessions.NotifyRunStatusChanged(ctx, row, run)
	members.revoked.Store(false)
	run.Revision++
	sessions.NotifyRunStatusChanged(ctx, row, run)

	var state sessionv1.SessionRunState
	readEvent(&state)
	require.Equal(t, row.ID, state.SessionId)
	require.Equal(t, run.Revision, state.Revision)
	require.Equal(t, run.AssistantMessageID, state.AssistantMessageId)
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING, state.Status)

	require.NoError(t, sessions.DeleteSession(ctx, row.ID))
	checkDeleted(row.ID, 3)
	_, err = create("private")
	require.ErrorIs(t, err, apperrors.ErrSessionNotFound)

	other.Version = 9007199254740993
	second := other
	second.SessionID = "second"
	wrong := other
	wrong.TenantID = 2
	wrongOwner := other
	wrongOwner.OwnerID = "bob"
	invalid := other
	invalid.Version = -1

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	before := members.checks.Load()
	events.Session.Deleted.EmitAfterCommit(canceled, []event.SessionEventData{other, wrong, wrongOwner, invalid, second})
	require.Equal(t, before+1, members.checks.Load())
	checkDeleted(other.SessionID, other.Version)
	checkDeleted(second.SessionID, second.Version)
}
