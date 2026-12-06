//go:build cgo

package personaltodo

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestTodoIMPreferenceAppliesAtDeliveryAcrossDevices(t *testing.T) {
	svc, db, now := setupTodos(t)
	*now = time.Now().UTC()
	web := todoContext(7, "alice")
	otherWorkspace := todoContext(8, "alice")
	for _, workspace := range []uint64{7, 8} {
		require.NoError(t, db.Create(&types.TenantMember{TenantID: workspace, UserID: "alice", Status: types.TenantMemberStatusActive}).Error)
	}
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, platform, mode, bot_identity, enabled) VALUES
		('channel8', 8, 'feishu', 'websocket', 'feishu:bot8', TRUE);
		INSERT INTO im_account_links VALUES (8, 'channel8', 'feishu', 'feishu:bot8', 'ou_alice', 'alice');
		UPDATE users SET preferences = '{"last_active_tenant_id":7}' WHERE id = 'alice';`).Error)
	store := imaccount.NewStore(db)
	create := func(ctxTitle string) string {
		todo, err := svc.Create(web, CreateInput{Fields: Fields{Title: value(ctxTitle), RemindAt: value(now.Format(time.RFC3339))}})
		require.NoError(t, err)
		return todo.ID
	}
	preferences, err := svc.GetPreferences(web)
	require.NoError(t, err)
	require.False(t, preferences.ReceiveIMReminders)
	create("Website only")
	require.NoError(t, svc.DeliverReminders(web))
	deliveries, err := store.DuePushes(web, *now)
	require.NoError(t, err)
	require.Empty(t, deliveries)

	item := create("Already scheduled")
	preferences, err = svc.SetPreferences(otherWorkspace, Preferences{ReceiveIMReminders: true})
	require.NoError(t, err)
	require.True(t, preferences.ReceiveIMReminders)
	preferences, err = svc.GetPreferences(web)
	require.NoError(t, err)
	require.True(t, preferences.ReceiveIMReminders)
	var owner types.User
	require.NoError(t, db.Select("preferences").Take(&owner, "id = ?", "alice").Error)
	require.NotNil(t, owner.Preferences.LastActiveTenantID)
	require.EqualValues(t, 7, *owner.Preferences.LastActiveTenantID)
	require.NoError(t, svc.DeliverReminders(web))
	deliveries, err = store.DuePushes(web, *now)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Equal(t, "todo:"+item, deliveries[0].SourceKey)
	require.EqualValues(t, 8, deliveries[0].TenantID)
	delivery := deliveries[0]
	claimed, err := store.ClaimPush(web, &delivery, *now)
	require.NoError(t, err)
	require.True(t, claimed)

	_, err = svc.SetPreferences(otherWorkspace, Preferences{})
	require.NoError(t, err)
	_, permitted, err := store.ClaimedPushContent(web, delivery)
	require.NoError(t, err)
	require.False(t, permitted)
	create("Off again")
	require.NoError(t, svc.DeliverReminders(web))
	deliveries, err = store.DuePushes(web, *now)
	require.NoError(t, err)
	require.Empty(t, deliveries)
	var notifications int64
	require.NoError(t, db.Model(&types.Notification{}).Count(&notifications).Error)
	require.EqualValues(t, 3, notifications)
}
