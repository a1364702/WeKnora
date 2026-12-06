//go:build cgo

package im

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestReminderCardSyncRechecksMembershipAfterSelectionAndClaim(t *testing.T) {
	db := newAccountPushTestDB(t)
	ctx := t.Context()
	store := imaccount.NewStore(db)
	member := types.TenantMember{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive}
	require.NoError(t, db.Create(&member).Error)
	sender := accountPushTestChannel(t, db, member.TenantID, "reminder-channel", member.UserID)
	now := time.Now().UTC()
	confirmed := now.Add(-time.Minute)
	delivery := imaccount.PushDelivery{
		ID: uuid.NewString(), Sender: sender, OwnerUserID: member.UserID, SourceKey: "todo:1",
		DueAt: confirmed, ReminderConfirmedAt: &confirmed, ReminderSequence: 2,
	}
	require.NoError(t, db.Create(&delivery).Error)
	for _, messageID := range []string{"om_claimed", "om_pending"} {
		require.NoError(t, store.RecordReminderMessage(ctx, delivery.ID, messageID, confirmed))
	}
	messages, err := store.DueReminderMessages(ctx, now, []string{sender.ChannelID})
	require.NoError(t, err)
	require.Len(t, messages, 2)

	claimed, err := store.ClaimReminderMessage(ctx, messages[0], now)
	require.NoError(t, err)
	require.True(t, claimed)
	allowed, err := store.CanSyncReminderMessage(ctx, messages[0], now)
	require.NoError(t, err)
	require.True(t, allowed)
	allowed, err = store.CanSyncReminderMessage(ctx, messages[0], now.Add(time.Minute))
	require.NoError(t, err)
	require.False(t, allowed, "an expired lease must not allow a card update")

	require.NoError(t, db.Delete(&member).Error)
	claimed, err = store.ClaimReminderMessage(ctx, messages[1], now)
	require.NoError(t, err)
	require.False(t, claimed, "membership may be revoked after the due-work query")
	allowed, err = store.CanSyncReminderMessage(ctx, messages[0], now)
	require.NoError(t, err)
	require.False(t, allowed, "membership may be revoked after the worker claims the card")
}
