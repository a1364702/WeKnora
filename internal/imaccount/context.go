package imaccount

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
)

type linkedAccountKey struct{}

type linkedAccount struct {
	sender Sender
	userID string
	store  *Store
}

func (store *Store) Authorize(ctx context.Context, sender Sender) (context.Context, string, error) {
	if !matchesSender(ctx, sender) {
		return ctx, "", ErrForbidden
	}
	userID, err := store.Resolve(ctx, sender)
	if err != nil {
		return ctx, "", err
	}
	return context.WithValue(ctx, linkedAccountKey{}, linkedAccount{sender: sender, userID: userID, store: store}), userID, nil
}

func matchesSender(ctx context.Context, sender Sender) bool {
	principal, ok := types.PrincipalFromContext(ctx)
	return ok && principal.Type == types.PrincipalIMUser && principal.ActingVia == "" &&
		types.PrincipalAuthSourceFromContext(ctx) == types.AuthSourceIM &&
		types.CallerFromContext(ctx).TenantID == sender.TenantID &&
		principal.ID == fmt.Sprintf("%d:%s:%s:%s", sender.TenantID, sender.ChannelID, sender.Platform, sender.SenderID)
}

func accountFromContext(ctx context.Context) (linkedAccount, bool) {
	account, ok := ctx.Value(linkedAccountKey{}).(linkedAccount)
	return account, ok && matchesSender(ctx, account.sender)
}

func HasLinkedAccount(ctx context.Context) bool {
	_, ok := accountFromContext(ctx)
	return ok
}

func PersonalOwner(ctx context.Context) (tenantID uint64, userID string, err error) {
	if account, ok := accountFromContext(ctx); ok {
		currentUser, resolveErr := account.store.Resolve(ctx, account.sender)
		if resolveErr != nil || currentUser != account.userID {
			return 0, "", ErrForbidden
		}
		return account.sender.TenantID, account.userID, nil
	}
	// 网页端个人数据属于登录账号，没有当前工作区时也可识别归属。
	caller, err := webAccountCaller(ctx)
	return caller.TenantID, caller.UserID, err
}
