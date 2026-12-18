package realtime

import (
	"context"
	"errors"
	"time"

	"github.com/centrifugal/centrifuge"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type tokenIDKey struct{}

// 账号频道只由服务端根据首帧认证结果分配，客户端声明的频道不参与授权。
func (s *server) onConnecting(ctx context.Context, e centrifuge.ConnectEvent) (centrifuge.ConnectReply, error) {
	if e.Transport.Protocol() != centrifuge.ProtocolTypeProtobuf {
		return centrifuge.ConnectReply{}, centrifuge.DisconnectInappropriateProtocol
	}

	user, _, err := s.users.ValidateToken(ctx, e.Token)
	if errors.Is(err, interfaces.ErrIdentityLookup) {
		return centrifuge.ConnectReply{}, centrifuge.DisconnectServerError
	}
	if err != nil || user == nil || user.ID == "" || !user.IsActive {
		return centrifuge.ConnectReply{}, centrifuge.DisconnectInvalidToken
	}
	token, err := s.users.GetAccessTokenByValue(ctx, e.Token)
	if err != nil {
		return centrifuge.ConnectReply{}, lookupDisconnect(err)
	}
	if !activeToken(token, user.ID) {
		return centrifuge.ConnectReply{}, centrifuge.DisconnectInvalidToken
	}

	return centrifuge.ConnectReply{
		Context: context.WithValue(ctx, tokenIDKey{}, token.ID),
		Credentials: &centrifuge.Credentials{
			UserID:   user.ID,
			ExpireAt: nextCheck(token),
		},
		Subscriptions: map[string]centrifuge.SubscribeOptions{accountChannel(user.ID): {}},
	}, nil
}

func (h *clientHandler) onRefresh(_ centrifuge.RefreshEvent, cb centrifuge.RefreshCallback) {
	cb(h.server.recheckIdentity(h.client.Context(), h.client.UserID(), h.tokenID))
}

// 只延长当前连接的复查期限，不能延长令牌有效期或切换账号。
func (s *server) recheckIdentity(ctx context.Context, userID, tokenID string) (centrifuge.RefreshReply, error) {
	token, err := s.users.GetAccessTokenByID(ctx, tokenID)
	if err != nil {
		return centrifuge.RefreshReply{}, lookupDisconnect(err)
	}
	if !activeToken(token, userID) {
		return centrifuge.RefreshReply{}, centrifuge.DisconnectInvalidToken
	}

	user, err := s.users.GetUserByID(ctx, userID)
	if err != nil {
		return centrifuge.RefreshReply{}, lookupDisconnect(err)
	}
	if user == nil || !user.IsActive {
		return centrifuge.RefreshReply{}, centrifuge.DisconnectInvalidToken
	}
	return centrifuge.RefreshReply{ExpireAt: nextCheck(token)}, nil
}

// 查不到账号或令牌时停止重连；存储故障时关闭当前连接，允许 SDK 退避重试。
func lookupDisconnect(err error) centrifuge.Disconnect {
	if errors.Is(err, repository.ErrTokenNotFound) || errors.Is(err, repository.ErrUserNotFound) {
		return centrifuge.DisconnectInvalidToken
	}
	return centrifuge.DisconnectServerError
}

func activeToken(token *types.AuthToken, userID string) bool {
	return token != nil && token.ID != "" && token.UserID == userID && token.TokenType == "access_token" &&
		!token.IsRevoked && token.ExpiresAt.After(time.Now())
}

func nextCheck(token *types.AuthToken) int64 {
	return min(token.ExpiresAt.Unix(), time.Now().Add(time.Minute).Unix())
}
