//go:build cgo

package im

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type accountPushTestAdapter struct {
	lifecycleTestAdapter
	calls     [][3]string
	reminders []accountReminderCall
	updated   []string
	updateErr error
	err       error
}

type accountReminderCall struct {
	recipient  string
	messageID  string
	reminderID string
	title      string
	details    string
}

func (adapter *accountPushTestAdapter) SendAccountPush(_ context.Context, recipient, id, content string) error {
	adapter.calls = append(adapter.calls, [3]string{recipient, id, content})
	return adapter.err
}

func (adapter *accountPushTestAdapter) SendAccountReminder(
	_ context.Context, recipient, messageID, reminderID, title, details string,
) (string, error) {
	adapter.reminders = append(adapter.reminders, accountReminderCall{
		recipient: recipient, messageID: messageID, reminderID: reminderID, title: title, details: details,
	})
	return "om_" + strconv.Itoa(len(adapter.reminders)), adapter.err
}

func (adapter *accountPushTestAdapter) MarkAccountReminderConfirmed(_ context.Context, messageID string) error {
	adapter.updated = append(adapter.updated, messageID)
	return adapter.updateErr
}

func newAccountPushTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newLifecycleTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.TenantMember{}))
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, is_active BOOLEAN, deleted_at DATETIME);
		INSERT INTO users VALUES ('alice', TRUE, NULL), ('bob', TRUE, NULL)`).Error)
	for _, migration := range []string{
		"000054_personal_todos", "000056_im_account_links", "000057_im_push", "000058_im_reminder_cards",
		"000059_im_reminder_confirmation", "000060_im_reminder_messages",
	} {
		sql, err := os.ReadFile("../../migrations/sqlite/" + migration + ".up.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(sql)).Error)
	}
	return db
}

func TestQueuedPersonalIMTurnDropsDisabledOwner(t *testing.T) {
	db := newAccountPushTestDB(t)
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	sender := accountPushTestChannel(t, db, 7, "channel", "alice")
	store := imaccount.NewStore(db)
	ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 7})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:feishu:ou_alice"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceIM)
	ctx, owner, err := store.Authorize(ctx, sender)
	require.NoError(t, err)
	require.Equal(t, "alice", owner)
	ctx, cancel := context.WithCancel(types.WithPersonalIMSessionOwner(ctx, "personal_im:alice"))
	defer cancel()
	require.NoError(t, db.Exec("UPDATE users SET is_active = FALSE WHERE id = 'alice'").Error)
	service := &Service{}
	service.executeQARequest(&qaRequest{ctx: ctx, cancel: cancel, userKey: "queued-personal-turn"})
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestAccountReminderRepeatsUntilVerifiedRecipientConfirms(t *testing.T) {
	db := newAccountPushTestDB(t)
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, agent_id, platform, bot_identity)
		VALUES ('channel', 7, 'agent', 'feishu', 'feishu:bot')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_account_links
		VALUES (7, 'channel', 'feishu', 'feishu:bot', 'ou_alice', 'alice')`).Error)
	ctx := t.Context()
	adapter := &accountPushTestAdapter{}
	store := imaccount.NewStore(db)
	svc := &Service{db: db, accounts: store, channels: map[string]*channelState{}}
	channel, err := svc.GetChannelByID("channel")
	require.NoError(t, err)
	svc.channels[channel.ID] = &channelState{Adapter: adapter, Channel: channel}
	require.NoError(t, db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return imaccount.EnqueuePush(tx, imaccount.PushRequest{
			TenantID: 7, OwnerUserID: "alice", SourceKey: "todo:1", Content: "Review the report",
			RequireConfirmation: true,
		}, time.Now().Add(-time.Minute))
	}))
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.reminders, 1)
	first := adapter.reminders[0]
	require.Equal(t, "ou_alice", first.recipient)
	require.Equal(t, "Review the report", first.title)
	require.Empty(t, first.details)
	var delivery imaccount.PushDelivery
	require.NoError(t, db.First(&delivery, "id = ?", first.reminderID).Error)
	require.Equal(t, 2, delivery.ReminderSequence)
	require.WithinDuration(t, time.Now().Add(time.Minute), delivery.DueAt, 2*time.Second)
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.reminders, 1)
	actor := delivery.Sender
	actor.SenderID = "ou_other"
	confirmed, err := store.ConfirmReminder(ctx, actor, first.reminderID)
	require.NoError(t, err)
	require.False(t, confirmed)
	require.NoError(t, db.Model(&delivery).Where("id = ?", delivery.ID).
		UpdateColumn("due_at", time.Now().Add(-time.Minute).UTC()).Error)
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.reminders, 2)
	require.NotEqual(t, first.messageID, adapter.reminders[1].messageID)
	require.Equal(t, first.reminderID, adapter.reminders[1].reminderID)
	confirmed, err = store.ConfirmReminder(ctx, delivery.Sender, first.reminderID)
	require.NoError(t, err)
	require.True(t, confirmed)
	receipt, err := imaccount.ReminderConfirmedAt(db.WithContext(ctx), 7, "alice", "todo:1")
	require.NoError(t, err)
	require.NotNil(t, receipt)
	confirmed, err = store.ConfirmReminder(ctx, delivery.Sender, first.reminderID)
	require.NoError(t, err)
	require.True(t, confirmed)
	again, err := imaccount.ReminderConfirmedAt(db.WithContext(ctx), 7, "alice", "todo:1")
	require.NoError(t, err)
	require.Equal(t, receipt, again)
	remaining, err := store.DuePushes(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Empty(t, remaining)
	require.NoError(t, store.RecordReminderMessage(ctx, delivery.ID, "om_late", time.Now()))
	require.NoError(t, svc.syncConfirmedReminderMessages(ctx, []string{channel.ID}))
	require.Empty(t, adapter.updated)
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).Where("id = ?", delivery.ID).
		UpdateColumn("reminder_confirmed_at", time.Now().UTC().Add(-time.Minute)).Error)
	adapter.updateErr = errors.New("temporary failure")
	require.NoError(t, svc.syncConfirmedReminderMessages(ctx, []string{channel.ID}))
	require.ElementsMatch(t, []string{"om_1", "om_2", "om_late"}, adapter.updated)
	require.NoError(t, svc.syncConfirmedReminderMessages(ctx, []string{channel.ID}))
	require.Len(t, adapter.updated, 3)
	adapter.updateErr = nil
	require.NoError(t, db.Table("im_reminder_messages").Where("delivery_id = ?", delivery.ID).
		UpdateColumn("retry_at", time.Now().UTC().Add(-time.Minute)).Error)
	require.NoError(t, svc.syncConfirmedReminderMessages(ctx, []string{channel.ID}))
	require.ElementsMatch(t, []string{"om_1", "om_2", "om_late"}, adapter.updated[3:])
	require.NoError(t, svc.syncConfirmedReminderMessages(ctx, []string{channel.ID}))
	require.Len(t, adapter.updated, 6)
}

func TestAccountReminderStaysConfirmableAfterLaterRetriesExhaust(t *testing.T) {
	for _, abandoned := range []bool{false, true} {
		name := "finish failed send"
		if abandoned {
			name = "expire final lease"
		}
		t.Run(name, func(t *testing.T) {
			db := newAccountPushTestDB(t)
			ctx := t.Context()
			store := imaccount.NewStore(db)
			require.NoError(t, db.Create(&types.TenantMember{
				TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
			}).Error)
			sender := accountPushTestChannel(t, db, 7, "channel", "alice")
			adapter := &accountPushTestAdapter{}
			svc := &Service{db: db, accounts: store, channels: map[string]*channelState{}}
			channel, err := svc.GetChannelByID(sender.ChannelID)
			require.NoError(t, err)
			svc.channels[channel.ID] = &channelState{Adapter: adapter, Channel: channel}
			require.NoError(t, imaccount.EnqueuePush(db, imaccount.PushRequest{
				TenantID: 7, OwnerUserID: "alice", SourceKey: "todo:1", Content: "Private title",
				RequireConfirmation: true, ReminderDetails: "Private details",
			}, time.Now().Add(-time.Minute)))
			require.NoError(t, svc.deliverAccountPushes(ctx))
			require.Len(t, adapter.reminders, 1)
			first := adapter.reminders[0]
			require.Equal(t, sender.SenderID, first.recipient)
			require.Equal(t, "Private title", first.title)
			require.Equal(t, "Private details", first.details)
			id := first.reminderID
			forceDue := func() {
				t.Helper()
				require.NoError(t, db.Model(&imaccount.PushDelivery{}).Where("id = ?", id).
					UpdateColumn("due_at", time.Now().UTC().Add(-time.Minute)).Error)
			}
			adapter.err = errors.New("send failed")
			for range imaccount.MaxPushAttempts - 1 {
				forceDue()
				require.NoError(t, svc.deliverAccountPushes(ctx))
			}
			require.Len(t, adapter.reminders, imaccount.MaxPushAttempts)
			second := adapter.reminders[1]
			require.NotEqual(t, first.messageID, second.messageID)
			wantSecond := first
			wantSecond.messageID = second.messageID
			require.Equal(t, wantSecond, second)
			for _, retry := range adapter.reminders[2:] {
				require.Equal(t, second, retry, "same card sequence must reuse its deduplication ID")
			}
			forceDue()
			var lastAttempt imaccount.PushDelivery
			require.NoError(t, db.Take(&lastAttempt, "id = ?", id).Error)
			if abandoned {
				claimed, err := store.ClaimPush(ctx, &lastAttempt, time.Now())
				require.NoError(t, err)
				require.True(t, claimed)
				forceDue()
			} else {
				lastAttempt.Attempts++
			}

			require.NoError(t, svc.deliverAccountPushes(ctx))
			expectedCalls := 1 + imaccount.MaxPushAttempts
			if abandoned {
				expectedCalls--
			}
			require.Len(t, adapter.reminders, expectedCalls)
			require.Equal(t, adapter.reminders[1], adapter.reminders[expectedCalls-1])
			var retired imaccount.PushDelivery
			require.NoError(t, db.Take(&retired, "id = ?", id).Error)
			require.Empty(t, retired.Content)
			require.Nil(t, retired.ReminderConfirmedAt)
			require.WithinDuration(t, time.Now().Add(24*time.Hour), retired.DueAt, 2*time.Second)
			require.NoError(t, store.FinishPush(ctx, lastAttempt, time.Now(), true, false))
			require.NoError(t, svc.deliverAccountPushes(ctx))
			require.Len(t, adapter.reminders, expectedCalls)

			require.NoError(t, db.Exec("UPDATE im_channels SET enabled = FALSE WHERE id = ?", sender.ChannelID).Error)
			confirmed, err := store.ConfirmReminder(ctx, sender, id)
			require.NoError(t, err)
			require.False(t, confirmed)
			require.NoError(t, db.Exec("UPDATE im_channels SET enabled = TRUE WHERE id = ?", sender.ChannelID).Error)
			confirmed, err = store.ConfirmReminder(ctx, sender, id)
			require.NoError(t, err)
			require.True(t, confirmed)
			receipt, err := imaccount.ReminderConfirmedAt(db, 7, "alice", "todo:1")
			require.NoError(t, err)
			require.NotNil(t, receipt)
			confirmed, err = store.ConfirmReminder(ctx, sender, id)
			require.NoError(t, err)
			require.True(t, confirmed)
			again, err := imaccount.ReminderConfirmedAt(db, 7, "alice", "todo:1")
			require.NoError(t, err)
			require.Equal(t, receipt, again)
			messages, err := store.DueReminderMessages(ctx, time.Now().Add(time.Minute), []string{sender.ChannelID})
			require.NoError(t, err)
			require.Len(t, messages, 1)
			require.Equal(t, "om_1", messages[0].MessageID)
		})
	}
}

func TestAccountReminderTerminalRetention(t *testing.T) {
	db := newAccountPushTestDB(t)
	ctx := t.Context()
	store := imaccount.NewStore(db)
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	sender := accountPushTestChannel(t, db, 7, "channel", "alice")
	now := time.Now().UTC().Add(-25 * time.Hour)
	for _, tc := range []struct {
		name     string
		sequence int
		sent     bool
		retained bool
	}{
		{name: "plain push", sequence: 0},
		{name: "first send failed", sequence: 1},
		{name: "later send failed", sequence: 2, retained: true},
		{name: "last card sent", sequence: 10, sent: true, retained: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delivery := imaccount.PushDelivery{
				ID: uuid.NewString(), Sender: sender, OwnerUserID: "alice", SourceKey: "todo:1",
				Content: "private", DueAt: now.Add(time.Minute), Attempts: imaccount.MaxPushAttempts,
				ReminderSequence: tc.sequence,
			}
			require.NoError(t, db.Create(&delivery).Error)
			require.NoError(t, store.FinishPush(ctx, delivery, now, tc.sent, !tc.sent))
			var retired imaccount.PushDelivery
			err := db.Take(&retired, "id = ?", delivery.ID).Error
			if !tc.retained {
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				return
			}
			require.NoError(t, err)
			require.Empty(t, retired.Content)
			require.Equal(t, now.Add(24*time.Hour), retired.DueAt)
			claimed, err := store.ClaimPush(ctx, &retired, retired.DueAt.Add(-time.Nanosecond))
			require.NoError(t, err)
			require.False(t, claimed)
			confirmed, err := store.ConfirmReminder(ctx, sender, retired.ID)
			require.NoError(t, err)
			require.False(t, confirmed)
			claimed, err = store.ClaimPush(ctx, &retired, retired.DueAt)
			require.NoError(t, err)
			require.False(t, claimed)
			require.ErrorIs(t, db.Take(&retired, "id = ?", retired.ID).Error, gorm.ErrRecordNotFound)
		})
	}
}

func TestAccountPushWorkerUsesBoundRecipientAndRechecksMembership(t *testing.T) {
	db := newAccountPushTestDB(t)
	member := types.TenantMember{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive}
	require.NoError(t, db.Create(&member).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, agent_id, platform, bot_identity)
		VALUES ('channel', 7, 'agent', 'test', 'test:bot')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_account_links
		VALUES (7, 'channel', 'test', 'test:bot', 'private-user', 'alice')`).Error)
	adapter := &accountPushTestAdapter{err: errors.New("temporary failure")}
	svc := &Service{db: db, accounts: imaccount.NewStore(db), channels: map[string]*channelState{}}
	channel, err := svc.GetChannelByID("channel")
	require.NoError(t, err)
	svc.channels[channel.ID] = &channelState{Adapter: adapter, Channel: channel}
	ctx := t.Context()
	queue := func() {
		require.NoError(t, db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return imaccount.EnqueuePush(tx, imaccount.PushRequest{
				TenantID: member.TenantID, OwnerUserID: member.UserID, ChannelID: channel.ID,
				SourceKey: "test", Content: "Private reminder",
			}, time.Now().Add(-time.Minute))
		}))
	}
	queue()
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.calls, 1)
	require.Equal(t, "private-user", adapter.calls[0][0])
	require.Equal(t, "Private reminder", adapter.calls[0][2])
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.calls, 1)
	adapter.err = nil
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).Where("id = ?", adapter.calls[0][1]).
		UpdateColumn("due_at", time.Now().Add(-time.Minute).UTC()).Error)
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.calls, 2)
	require.Equal(t, adapter.calls[0], adapter.calls[1])
	queue()
	require.NoError(t, db.Delete(&member).Error)
	require.NoError(t, svc.deliverAccountPushes(ctx))
	require.Len(t, adapter.calls, 2)
	var remaining int64
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).Count(&remaining).Error)
	require.Zero(t, remaining)
}

func accountPushTestChannel(t *testing.T, db *gorm.DB, tenantID uint64, channelID, owner string) imaccount.Sender {
	t.Helper()
	sender := imaccount.Sender{
		TenantID: tenantID, ChannelID: channelID, Platform: "feishu",
		BotIdentity: "feishu:bot", SenderID: "ou_" + owner,
	}
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, agent_id, platform, bot_identity, mode)
		VALUES (?, ?, 'agent', ?, ?, 'websocket')`, channelID, tenantID, sender.Platform, sender.BotIdentity).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_account_links VALUES (?, ?, ?, ?, ?, ?)`,
		tenantID, channelID, sender.Platform, sender.BotIdentity, sender.SenderID, owner).Error)
	return sender
}

func TestAccountPushWorkersSkipOtherOwnersAndRetireInvalidWork(t *testing.T) {
	db := newAccountPushTestDB(t)
	ctx := t.Context()
	store := imaccount.NewStore(db)
	server := miniredis.RunT(t)
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	now := time.Now().UTC()
	seed := func(channelID string, count int, dueAt time.Time) {
		t.Helper()
		sender := accountPushTestChannel(t, db, 7, channelID, "alice")
		confirmed := now.Add(-time.Hour)
		for index := 0; index < count; index++ {
			id := fmt.Sprintf("%s-push-%02d", channelID, index)
			require.NoError(t, db.Create(&imaccount.PushDelivery{
				ID: id, Sender: sender, OwnerUserID: "alice", SourceKey: id, Content: "private", DueAt: dueAt,
			}).Error)
			id = fmt.Sprintf("%s-card-%02d", channelID, index)
			require.NoError(t, db.Create(&imaccount.PushDelivery{
				ID: id, Sender: sender, OwnerUserID: "alice", SourceKey: id, DueAt: dueAt,
				ReminderSequence: 2, ReminderConfirmedAt: &confirmed,
			}).Error)
			require.NoError(t, store.RecordReminderMessage(ctx, id, id, dueAt))
		}
	}
	const backlog = 31
	seed("disabled", backlog, now.Add(-5*time.Minute))
	seed("deleted", backlog, now.Add(-4*time.Minute))
	seed("unready", backlog, now.Add(-3*time.Minute))
	seed("remote", backlog, now.Add(-2*time.Minute))
	seed("local", 1, now.Add(-time.Minute))
	require.NoError(t, db.Exec("UPDATE im_channels SET enabled = FALSE WHERE id = 'disabled'").Error)
	require.NoError(t, db.Exec("UPDATE im_channels SET deleted_at = ? WHERE id = 'deleted'", now).Error)
	newWorker := func(instance, channelID string) (*Service, *accountPushTestAdapter) {
		t.Helper()
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		svc := &Service{
			db: db, accounts: store, channels: map[string]*channelState{}, redis: client, instanceID: instance,
		}
		channel, err := svc.GetChannelByID(channelID)
		require.NoError(t, err)
		adapter := &accountPushTestAdapter{}
		svc.channels[channelID] = &channelState{Adapter: adapter, Channel: channel}
		require.True(t, svc.tryAcquireWSLeader(channelID))
		return svc, adapter
	}
	local, localAdapter := newWorker("worker-local", "local")
	remote, remoteAdapter := newWorker("worker-remote", "remote")
	local.channels["remote"] = remote.channels["remote"] // Simulate a stale local adapter after ownership moved.
	require.NoError(t, local.deliverAccountPushes(ctx))
	require.Len(t, localAdapter.calls, 1)
	require.Equal(t, []string{"local-card-00"}, localAdapter.updated)
	require.Empty(t, remoteAdapter.calls)
	require.Empty(t, remoteAdapter.updated)
	var count int64
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).
		Where("channel_id IN ? AND reminder_confirmed_at IS NULL", []string{"disabled", "deleted"}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Table("im_reminder_messages").Where(`
		(delivery_id LIKE 'disabled-%' OR delivery_id LIKE 'deleted-%') AND retry_at IS NULL`).Count(&count).Error)
	require.EqualValues(t, 2*backlog, count)
	require.NoError(t, db.Table("im_reminder_messages").Where(`
		(delivery_id LIKE 'remote-%' OR delivery_id LIKE 'unready-%') AND retry_at IS NOT NULL
		AND attempts = 0`).Count(&count).Error)
	require.EqualValues(t, 2*backlog, count)
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).Where(`channel_id IN ('remote', 'unready')
		AND reminder_confirmed_at IS NULL AND attempts = 0`).Count(&count).Error)
	require.EqualValues(t, 2*backlog, count)
	for range 2 {
		require.NoError(t, remote.deliverAccountPushes(ctx))
	}
	require.Len(t, remoteAdapter.calls, backlog)
	require.Len(t, remoteAdapter.updated, backlog)
}

func TestConfirmReminderAuthenticatesClickAndAcknowledgesOnlyMatchingSiblings(t *testing.T) {
	db := newAccountPushTestDB(t)
	ctx := t.Context()
	store := imaccount.NewStore(db)
	for _, member := range []types.TenantMember{
		{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive},
		{TenantID: 7, UserID: "bob", Status: types.TenantMemberStatusActive},
		{TenantID: 8, UserID: "alice", Status: types.TenantMemberStatusActive},
	} {
		require.NoError(t, db.Create(&member).Error)
	}
	clicked := accountPushTestChannel(t, db, 7, "clicked", "alice")
	sibling := accountPushTestChannel(t, db, 7, "sibling", "alice")
	otherOwner := accountPushTestChannel(t, db, 7, "other-owner", "bob")
	otherTenant := accountPushTestChannel(t, db, 8, "other-tenant", "alice")
	now := time.Now().UTC()
	for _, request := range []imaccount.PushRequest{
		{TenantID: 7, OwnerUserID: "alice", SourceKey: "todo:1", Content: "shared", RequireConfirmation: true},
		{TenantID: 7, OwnerUserID: "alice", SourceKey: "todo:2", Content: "other source", RequireConfirmation: true},
		{TenantID: 7, OwnerUserID: "bob", SourceKey: "todo:1", Content: "other owner", RequireConfirmation: true},
		{TenantID: 8, OwnerUserID: "alice", SourceKey: "todo:1", Content: "other tenant", RequireConfirmation: true},
		{TenantID: 7, OwnerUserID: "alice", SourceKey: "todo:1", Content: "plain"},
	} {
		require.NoError(t, imaccount.EnqueuePush(db, request, now.Add(-time.Minute)))
	}
	var delivery imaccount.PushDelivery
	require.NoError(t, db.First(&delivery, "channel_id = ? AND source_key = ? AND reminder_sequence > 0",
		clicked.ChannelID, "todo:1").Error)
	claimed, err := store.ClaimPush(ctx, &delivery, now)
	require.NoError(t, err)
	require.True(t, claimed)
	wrongSender := clicked
	wrongSender.SenderID = "ou_other"
	for _, actor := range []imaccount.Sender{sibling, otherOwner, otherTenant, wrongSender} {
		confirmed, err := store.ConfirmReminder(ctx, actor, delivery.ID)
		require.NoError(t, err)
		require.False(t, confirmed)
	}
	var count int64
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).
		Where("reminder_confirmed_at IS NOT NULL").Count(&count).Error)
	require.Zero(t, count)
	confirmed, err := store.ConfirmReminder(ctx, clicked, delivery.ID)
	require.NoError(t, err)
	require.True(t, confirmed)
	var receipts []imaccount.PushDelivery
	require.NoError(t, db.Where("reminder_confirmed_at IS NOT NULL").Find(&receipts).Error)
	require.Len(t, receipts, 2)
	for _, receipt := range receipts {
		require.Contains(t, []string{clicked.ChannelID, sibling.ChannelID}, receipt.ChannelID)
		require.Equal(t, "todo:1", receipt.SourceKey)
		require.Empty(t, receipt.Content)
	}
	require.NoError(t, store.FinishPush(ctx, delivery, now, true, false))
	deliveries, err := store.DuePushes(ctx, now.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, deliveries, 6)
	for _, pending := range deliveries {
		require.NotEqual(t, "shared", pending.Content)
	}
}
