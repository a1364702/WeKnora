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

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type realtimeUsers struct {
	interfaces.UserService       // 只实现建连和身份复查涉及的方法。
	tokenErr               error // 模拟令牌查询失败。
	userErr                error // 模拟账号查询失败。
	disabled               bool  // 模拟建连后停用账号。
}

func (realtimeUsers) ValidateToken(_ context.Context, token string) (*types.User, uint64, error) {
	if token == "unavailable" {
		return nil, 0, interfaces.ErrIdentityLookup
	}
	if token != "valid" {
		return nil, 0, errors.New("invalid token")
	}
	return &types.User{ID: "alice", IsActive: true}, 1, nil
}

func (realtimeUsers) GetAccessTokenByValue(context.Context, string) (*types.AuthToken, error) {
	return &types.AuthToken{ID: "t1", UserID: "alice", TokenType: "access_token", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (u realtimeUsers) GetAccessTokenByID(ctx context.Context, id string) (*types.AuthToken, error) {
	if u.tokenErr != nil {
		return nil, u.tokenErr
	}
	if id != "t1" {
		return nil, repository.ErrTokenNotFound
	}
	return u.GetAccessTokenByValue(ctx, "valid")
}

func (u realtimeUsers) GetUserByID(_ context.Context, id string) (*types.User, error) {
	return &types.User{ID: id, IsActive: !u.disabled}, u.userErr
}

type realtimeCleaner struct {
	interfaces.ResourceCleaner                   // 捕获节点注册的清理函数。
	shutdown                   types.CleanupFunc // 在用例结束时关闭节点。
}

func (c *realtimeCleaner) RegisterWithName(_ string, fn types.CleanupFunc) { c.shutdown = fn }

func TestAccountConnection(t *testing.T) {
	cleaner := &realtimeCleaner{}
	node, err := NewNode(realtimeUsers{}, nil, cleaner)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleaner.shutdown()) })
	ws := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(ws.Close)

	_, _, err = dialAccount(t, ws.URL, "invalid").ReadMessage()
	require.True(t, websocket.IsCloseError(err, int(centrifuge.DisconnectInvalidToken.Code)), "%v", err)
	_, _, err = dialAccount(t, ws.URL, "unavailable").ReadMessage()
	require.True(t, websocket.IsCloseError(err, int(centrifuge.DisconnectServerError.Code)), "%v", err)

	conn := dialAccount(t, ws.URL, "valid")
	kind, frame, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, websocket.BinaryMessage, kind)
	reply, err := protocol.NewProtobufReplyDecoder(frame).Decode()
	require.NoError(t, err)
	require.NotNil(t, reply.Connect)
	require.Len(t, reply.Connect.Subs, 1)
	require.Contains(t, reply.Connect.Subs, "account:alice")
}

type deniedMembership struct {
	interfaces.TenantMemberService // 模拟有效账号未加入指定租户。
}

func (deniedMembership) GetMembership(context.Context, string, uint64) (*types.TenantMember, error) {
	return nil, nil
}

func TestRejectUnjoinedTenant(t *testing.T) {
	cleaner := &realtimeCleaner{}
	node, err := NewNode(realtimeUsers{}, deniedMembership{}, cleaner)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cleaner.shutdown()) })
	ws := httptest.NewServer(centrifuge.NewWebsocketHandler(node, centrifuge.WebsocketConfig{}))
	t.Cleanup(ws.Close)
	_, _, err = dialAccountTenant(t, ws.URL, "valid", "3").ReadMessage()
	require.True(t, websocket.IsCloseError(err, int(centrifuge.DisconnectPermissionDenied.Code)))
}

func dialAccount(t *testing.T, url, token string) *websocket.Conn {
	t.Helper()
	return dialAccountTenant(t, url, token, "")
}

func dialAccountTenant(t *testing.T, url, token, tenant string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"centrifuge-protobuf"}}
	conn, _, err := dialer.Dial("ws"+url[4:], nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	cmd, err := protocol.NewProtobufCommandEncoder().Encode(&protocol.Command{
		Id: 1,
		Connect: &protocol.ConnectRequest{
			Token: token,
			Data:  []byte(tenant),
			Subs:  map[string]*protocol.SubscribeRequest{"account:bob": {}},
		},
	})
	require.NoError(t, err)
	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, cmd))
	return conn
}

func TestRecheckIdentity(t *testing.T) {
	s := server{users: realtimeUsers{}}
	reply, err := s.recheckIdentity(t.Context(), "alice", "t1")
	require.NoError(t, err)
	require.Greater(t, reply.ExpireAt, time.Now().Unix())
	require.LessOrEqual(t, reply.ExpireAt, time.Now().Add(time.Minute).Unix())

	_, err = s.recheckIdentity(t.Context(), "bob", "t1")
	require.ErrorIs(t, err, centrifuge.DisconnectInvalidToken)
	_, err = s.recheckIdentity(t.Context(), "alice", "missing")
	require.ErrorIs(t, err, centrifuge.DisconnectInvalidToken)

	for _, users := range []realtimeUsers{{disabled: true}, {userErr: repository.ErrUserNotFound}} {
		s.users = users
		_, err = s.recheckIdentity(t.Context(), "alice", "t1")
		require.ErrorIs(t, err, centrifuge.DisconnectInvalidToken)
	}
	for _, users := range []realtimeUsers{{tokenErr: context.DeadlineExceeded}, {userErr: context.DeadlineExceeded}} {
		s.users = users
		_, err = s.recheckIdentity(t.Context(), "alice", "t1")
		require.ErrorIs(t, err, centrifuge.DisconnectServerError)
	}
}
