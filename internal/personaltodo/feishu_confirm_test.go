package personaltodo

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeishuConfirmationIsScopedAndSingleUse(t *testing.T) {
	queue := &FeishuConfirmations{}
	service := NewService(nil)
	sender := FeishuSender{TenantID: 7, ChannelID: "channel", SenderID: "alice"}
	other := sender
	other.SenderID = "bob"
	code := ""
	preview := func(_ context.Context, key, summary string) error {
		code = key
		require.Equal(t, "create buy milk", summary)
		return nil
	}
	ctx := WithFeishuTodoTurn(service.WithFeishuAccess(t.Context(), sender), "alice", queue, preview)
	wrongSender := WithFeishuTodoTurn(service.WithFeishuAccess(t.Context(), other), "alice", queue, nil)
	otherOwner := WithFeishuTodoTurn(service.WithFeishuAccess(t.Context(), sender), "bob", queue, nil)
	applied := 0
	apply := func(context.Context) error { applied++; return nil }
	require.NoError(t, StageFeishuTodoChange(ctx, "create", "create buy milk", apply))
	require.NotEmpty(t, code)
	require.Zero(t, applied)
	require.ErrorIs(t, StageFeishuTodoChange(ctx, "delete", "anything", apply), ErrFeishuConfirmationBusy)
	allowed := func(name string) bool { return name == "create" }
	require.ErrorIs(t, queue.Resolve(wrongSender, code, true, allowed), ErrFeishuConfirmation)
	require.ErrorIs(t, queue.Resolve(otherOwner, code, true, allowed), ErrFeishuConfirmation)
	require.ErrorIs(t, queue.Resolve(ctx, code, true, func(string) bool { return false }), ErrFeishuConfirmation)
	require.NoError(t, queue.Resolve(ctx, code, true, allowed))
	require.ErrorIs(t, queue.Resolve(ctx, code, true, allowed), ErrFeishuConfirmation)
	require.Equal(t, 1, applied)
}

func TestFeishuConfirmationFailedPreviewDiscardsProposal(t *testing.T) {
	queue := &FeishuConfirmations{}
	service := NewService(nil)
	sender := FeishuSender{TenantID: 7, ChannelID: "channel", SenderID: "alice"}
	failed := errors.New("preview failed")
	code := ""
	ctx := WithFeishuTodoTurn(service.WithFeishuAccess(t.Context(), sender), "alice", queue, func(_ context.Context, key, _ string) error {
		code = key
		return failed
	})
	require.ErrorIs(t, StageFeishuTodoChange(ctx, "delete", "delete buy milk", func(context.Context) error {
		t.Fatal("proposal must not run")
		return nil
	}), failed)
	require.ErrorIs(t, queue.Resolve(ctx, code, true, func(string) bool { return true }), ErrFeishuConfirmation)
}
