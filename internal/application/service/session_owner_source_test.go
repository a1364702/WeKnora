package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func TestCreateSessionStampsOwnerSourceServerSide(t *testing.T) {
	repo := &recordingSessionRepo{}
	svc := &sessionService{sessionRepo: repo}
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "u-1")
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "u-1"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)

	_, err := svc.CreateSession(ctx, &types.Session{
		TenantID: 1, UserID: "u-1", OwnerAuthSource: "api_signed_token",
	})
	require.NoError(t, err)
	require.Equal(t, types.AuthSourceWeb, repo.created.OwnerAuthSource)
}

type recordingSessionRepo struct {
	interfaces.SessionRepository
	created *types.Session
}

func TestCreateSessionOnceRejectsUntrustedIntent(t *testing.T) {
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	const key = "a82bb63b-1dac-42ab-a185-17921c4a9c14"
	// 没有仓储：不合格的请求必须在尝试读写回执前失败。
	reject := func(c context.Context, row types.Session, requestID string) {
		t.Helper()
		_, err := (&sessionService{}).CreateSessionOnce(c, &row, requestID)
		require.ErrorIs(t, err, apperrors.ErrInvalidSessionCreateRequest)
	}
	row := types.Session{TenantID: 1, UserID: "alice"}
	reject(ctx, row, "invalid")
	reject(ctx, row, "00000000-0000-0000-0000-000000000000")
	reject(ctx, types.Session{TenantID: 2, UserID: "alice"}, key)
	reject(ctx, types.Session{TenantID: 1, UserID: "bob"}, key)
	reject(ctx, types.Session{TenantID: 1, UserID: "alice", Kind: types.SessionKindAssistant}, key)
	reject(types.WithPrincipalAuthSource(ctx, types.AuthSourceIM), row, key)
	reject(types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"}), row, key)
}

func (r *recordingSessionRepo) Create(_ context.Context, s *types.Session) (*types.Session, error) {
	copied := *s
	r.created = &copied
	return &copied, nil
}
