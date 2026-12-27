package realtime

import (
	"context"
	"errors"
	"strconv"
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

	account := Target{AccountID: user.ID}
	channels := map[string]centrifuge.SubscribeOptions{account.channel(): {}}
	// Connect.data 只声明正在查看的租户，频道中的账号始终取自已验证身份。
	if len(e.Data) > 0 {
		tenantID, err := strconv.ParseUint(string(e.Data), 10, 64)
		if err != nil || tenantID == 0 {
			return centrifuge.ConnectReply{}, centrifuge.DisconnectBadRequest
		}
		allowed, err := CanViewTenant(ctx, s.members, user.ID, tenantID)
		if err != nil {
			return centrifuge.ConnectReply{}, centrifuge.DisconnectServerError
		}
		if !allowed {
			return centrifuge.ConnectReply{}, centrifuge.DisconnectPermissionDenied
		}
		account.TenantID = tenantID
		channels[account.channel()] = centrifuge.SubscribeOptions{}
	}
	return centrifuge.ConnectReply{
		Context: context.WithValue(ctx, tokenIDKey{}, token.ID),
		Credentials: &centrifuge.Credentials{
			UserID:   user.ID,
			ExpireAt: nextCheck(token),
		},
		Subscriptions: channels,
	}, nil
}

// CanViewTenant 在建连和投递时复查当前成员资格，不代表拥有具体资源的读取权限。
func CanViewTenant(
	ctx context.Context, members interfaces.TenantMemberService, userID string, tenantID uint64,
) (bool, error) {
	member, err := members.GetMembership(ctx, userID, tenantID)
	if err != nil {
		return false, err
	}
	return member != nil &&
		member.Status == types.TenantMemberStatusActive &&
		member.Role.HasPermission(types.TenantRoleViewer), nil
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
