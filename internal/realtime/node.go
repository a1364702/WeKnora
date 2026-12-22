package realtime

import (
	"context"
	"time"

	"github.com/centrifugal/centrifuge"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type server struct {
	members interfaces.TenantMemberService // 核对当前连接请求的租户范围。
	users   interfaces.UserService         // 所有连接共用的账号与令牌查询服务。
}

// NewNode 启动进程内的账号连接服务，连接和订阅由 Centrifuge 管理。
func NewNode(
	users interfaces.UserService,
	members interfaces.TenantMemberService,
	cleaner interfaces.ResourceCleaner,
) (*centrifuge.Node, error) {
	node, err := centrifuge.New(centrifuge.Config{})
	if err != nil {
		return nil, err
	}

	s := &server{users: users, members: members}
	node.OnConnecting(s.onConnecting)
	node.OnConnect(s.onConnect)

	if err := node.Run(); err != nil {
		return nil, err
	}
	cleaner.RegisterWithName("Realtime", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return node.Shutdown(ctx)
	})
	return node, nil
}

type clientHandler struct {
	server  *server            // 通过节点共享的服务复查身份。
	client  *centrifuge.Client // 当前连接，账号和生命周期由 Centrifuge 管理。
	tokenID string             // 建连时绑定的令牌记录 ID，不保存原始 JWT。
}

func (s *server) onConnect(client *centrifuge.Client) {
	tokenID, ok := client.Context().Value(tokenIDKey{}).(string)
	if !ok || tokenID == "" {
		client.Disconnect(centrifuge.DisconnectInvalidToken)
		return
	}

	handler := &clientHandler{server: s, client: client, tokenID: tokenID}
	client.OnRefresh(handler.onRefresh)
}
