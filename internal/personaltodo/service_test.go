//go:build cgo

package personaltodo

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func todoContext(tenant uint64, user string) context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, tenant)
	ctx = context.WithValue(ctx, types.UserIDContextKey, user)
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	return types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
}

func value(input string) *string { return &input }

func setupTodos(t *testing.T) (*Service, *gorm.DB, *time.Time) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "todos.db") + "?_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=on"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	up, err := os.ReadFile("../../migrations/sqlite/000054_personal_todos.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	require.NoError(t, db.Exec(`CREATE TABLE im_channels (id TEXT PRIMARY KEY, tenant_id BIGINT, platform TEXT,
		mode TEXT, bot_identity TEXT, enabled BOOLEAN, deleted_at DATETIME, credentials TEXT NOT NULL DEFAULT '{}')`).Error)
	for _, name := range []string{
		"000056_im_account_links", "000057_im_push", "000058_im_reminder_cards", "000059_im_reminder_confirmation",
		"000060_im_reminder_messages", "000061_personal_todos_account",
	} {
		migration, err := os.ReadFile("../../migrations/sqlite/" + name + ".up.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(migration)).Error)
	}
	require.NoError(t, db.AutoMigrate(&types.TenantMember{}, &types.Notification{}))
	require.NoError(t, db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, is_active BOOLEAN, deleted_at DATETIME, preferences TEXT DEFAULT '{}');
		INSERT INTO users (id, is_active) VALUES ('alice', TRUE), ('bob', TRUE), ('inactive', FALSE)`).Error)
	trustMigration, err := os.ReadFile("../../migrations/sqlite/000062_im_account_trust.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(trustMigration)).Error)
	now := time.Date(2026, time.December, 4, 1, 30, 0, 0, time.UTC)
	svc := NewService(db)
	svc.now = func() time.Time { return now }
	t.Cleanup(func() {
		down, err := os.ReadFile("../../migrations/sqlite/000054_personal_todos.down.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(down)).Error)
	})
	return svc, db, &now
}

func TestTodoScopeIdempotencyAndRevision(t *testing.T) {
	svc, _, _ := setupTodos(t)
	ctx := todoContext(7, "alice")
	input := CreateInput{Fields: Fields{Title: value("Read the report")}, IdempotencyKey: "request-1"}
	todo, err := svc.Create(ctx, input)
	require.NoError(t, err)
	switched := todoContext(8, "alice")
	retry, err := svc.Create(switched, input)
	require.NoError(t, err)
	require.Equal(t, todo.ID, retry.ID)
	items, err := svc.List(switched, ListFilter{})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, todo.ID, items[0].ID)
	other := todoContext(7, "bob")
	_, err = svc.Get(other, todo.ID)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = svc.Update(other, todo.ID, UpdateInput{Revision: 1, Status: value(Completed)})
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, svc.Delete(other, todo.ID, todo.Revision), ErrNotFound)
	items, err = svc.List(other, ListFilter{})
	require.NoError(t, err)
	require.Empty(t, items)
	separate, err := svc.Create(other, input)
	require.NoError(t, err)
	require.NotEqual(t, todo.ID, separate.ID)
	im := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalIMUser, ID: "alice"})
	automation := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"})
	for _, forbidden := range []context.Context{context.Background(), im, automation} {
		_, err := svc.List(forbidden, ListFilter{})
		require.ErrorIs(t, err, ErrForbidden)
	}
	sameCaller, err := svc.Get(types.WithExecutionTenant(ctx, 8), todo.ID)
	require.NoError(t, err)
	require.Equal(t, todo.ID, sameCaller.ID)
	updated, err := svc.Update(switched, todo.ID, UpdateInput{Revision: todo.Revision, Status: value(Completed)})
	require.NoError(t, err)
	require.EqualValues(t, 2, updated.Revision)
	_, err = svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Fields: Fields{Title: value("Stale change")}})
	require.ErrorIs(t, err, ErrConflict)
	stored, err := svc.Get(ctx, todo.ID)
	require.NoError(t, err)
	require.Equal(t, Completed, stored.Status)
	require.Equal(t, todo.Title, stored.Title)
	require.NoError(t, svc.Delete(todoContext(0, "alice"), todo.ID, updated.Revision))
	_, err = svc.Get(ctx, todo.ID)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestTodoReminderQueuesOnlyOptedInPrivateBindings(t *testing.T) {
	svc, db, now := setupTodos(t)
	for _, member := range []types.TenantMember{
		{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive},
		{TenantID: 7, UserID: "bob", Status: types.TenantMemberStatusActive},
		{TenantID: 8, UserID: "alice", Status: types.TenantMemberStatusActive},
	} {
		require.NoError(t, db.Create(&member).Error)
	}
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, platform, mode, bot_identity, enabled, deleted_at) VALUES
		('feishu-7', 7, 'feishu', 'websocket', 'feishu:app7', TRUE, NULL),
		('other-7', 7, 'other-platform', 'webhook', 'other:app7', TRUE, NULL),
		('feishu-8', 8, 'feishu', 'websocket', 'feishu:app8', TRUE, NULL),
		('off-7', 7, 'feishu', 'websocket', 'feishu:off7', FALSE, NULL)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_account_links VALUES
		(7, 'feishu-7', 'feishu', 'feishu:app7', 'ou_alice', 'alice'),
		(7, 'feishu-7', 'feishu', 'feishu:app7', 'ou_bob', 'bob'),
		(7, 'other-7', 'other-platform', 'other:app7', 'alice-other', 'alice'),
		(8, 'feishu-8', 'feishu', 'feishu:app8', 'ou_alice', 'alice'),
		(7, 'off-7', 'feishu', 'feishu:off7', 'ou_alice', 'alice')`).Error)

	ctx := todoContext(7, "alice")
	imEnabled := true
	remindAt := value(now.Add(-time.Minute).Format(time.RFC3339))
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{
		Title: value("Review the report"), Notes: value("private notes"), RemindAt: remindAt, RemindViaIM: &imEnabled,
	}})
	require.NoError(t, err)
	_, err = svc.Create(ctx, CreateInput{Fields: Fields{Title: value("In-app only"), RemindAt: remindAt}})
	require.NoError(t, err)
	require.NoError(t, svc.DeliverReminders(ctx))
	require.NoError(t, svc.DeliverReminders(ctx))
	store := imaccount.NewStore(db)
	deliveries, err := store.DuePushes(ctx, *now)
	require.NoError(t, err)
	require.Len(t, deliveries, 2)
	var targets []string
	for _, delivery := range deliveries {
		targets = append(targets, delivery.ChannelID)
		require.Equal(t, "alice", delivery.OwnerUserID)
		title, details := delivery.ReminderText()
		require.Equal(t, "Review the report", title)
		require.Contains(t, details, "private notes")
		require.Contains(t, details, now.Add(-time.Minute).UTC().Format("2006-01-02 15:04"))
		require.Equal(t, 1, delivery.ReminderSequence)
	}
	require.ElementsMatch(t, []string{"feishu-7", "other-7"}, targets)
	var notices int64
	require.NoError(t, db.Model(&types.Notification{}).Count(&notices).Error)
	require.EqualValues(t, 2, notices)

	require.NoError(t, store.Revoke(ctx, "feishu-7"))
	deliveries, err = store.DuePushes(ctx, *now)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	delivery, stale := deliveries[0], deliveries[0]
	claimed, err := store.ClaimPush(ctx, &delivery, *now)
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = store.ClaimPush(ctx, &stale, *now)
	require.NoError(t, err)
	require.False(t, claimed)
	require.NoError(t, store.FinishPush(ctx, delivery, *now, false, true))
	deliveries, err = store.DuePushes(ctx, now.Add(31*time.Second))
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Equal(t, delivery.ID, deliveries[0].ID)
	require.NoError(t, svc.Delete(todoContext(8, "alice"), todo.ID, todo.Revision))
	allowed, err := store.CanPush(ctx, delivery)
	require.NoError(t, err)
	require.False(t, allowed)
}

func TestTodoReminderEditRefreshesAnAlreadyClaimedPush(t *testing.T) {
	svc, db, now := setupTodos(t)
	*now = time.Now().UTC()
	ctx := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, platform, mode, bot_identity, enabled)
		VALUES ('channel', 7, 'feishu', 'websocket', 'feishu:bot', TRUE);
		INSERT INTO im_account_links VALUES (7, 'channel', 'feishu', 'feishu:bot', 'ou_alice', 'alice')`).Error)
	enabled := true
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{
		Title: value("Old title"), Notes: value("Removed notes"),
		RemindAt: value(now.Add(-time.Minute).Format(time.RFC3339)), RemindViaIM: &enabled,
	}})
	require.NoError(t, err)
	require.NoError(t, svc.DeliverReminders(ctx))
	store := imaccount.NewStore(db)
	queued, err := store.DuePushes(ctx, *now)
	require.NoError(t, err)
	require.Len(t, queued, 1)
	stale := queued[0]
	claimed, err := store.ClaimPush(ctx, &stale, *now)
	require.NoError(t, err)
	require.True(t, claimed)

	_, err = svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Fields: Fields{
		Title: value("New title"), Notes: value(""),
	}})
	require.NoError(t, err)
	content, allowed, err := store.ClaimedPushContent(ctx, stale)
	require.NoError(t, err)
	require.True(t, allowed)
	stale.Content = content
	title, details := stale.ReminderText()
	require.Equal(t, "New title", title)
	require.NotContains(t, details, "Removed notes")
	confirmed, err := store.ConfirmReminder(ctx, stale.Sender, stale.ID)
	require.NoError(t, err)
	require.True(t, confirmed)
}

func TestDisabledAccountLosesClaimedRemindersAndLinkedAccess(t *testing.T) {
	svc, db, now := setupTodos(t)
	*now = time.Now().UTC()
	web := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, platform, mode, bot_identity, enabled)
		VALUES ('channel', 7, 'feishu', 'websocket', 'feishu:bot', TRUE)`).Error)
	store := imaccount.NewStore(db)
	sender := imaccount.Sender{TenantID: 7, ChannelID: "channel", Platform: "feishu", BotIdentity: "feishu:bot", SenderID: "ou_alice"}
	pairing, err := store.Issue(web, sender.ChannelID)
	require.NoError(t, err)
	require.NoError(t, store.Consume(t.Context(), sender, pairing.Code))
	im := types.WithCaller(t.Context(), types.Caller{TenantID: 7, UserID: "system-7"})
	im = types.WithPrincipal(im, types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:feishu:ou_alice"})
	im = types.WithPrincipalAuthSource(im, types.AuthSourceIM)
	linked, _, err := store.Authorize(im, sender)
	require.NoError(t, err)
	enabled := true
	_, err = svc.Create(web, CreateInput{Fields: Fields{
		Title: value("Private reminder"), RemindAt: value(now.Add(-time.Minute).Format(time.RFC3339)), RemindViaIM: &enabled,
	}})
	require.NoError(t, err)
	require.NoError(t, svc.DeliverReminders(t.Context()))
	queued, err := store.DuePushes(t.Context(), *now)
	require.NoError(t, err)
	require.Len(t, queued, 1)
	delivery := queued[0]
	claimed, err := store.ClaimPush(t.Context(), &delivery, *now)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, db.Exec(`UPDATE users SET is_active = FALSE WHERE id = 'alice'`).Error)
	_, err = svc.List(linked, ListFilter{})
	require.ErrorIs(t, err, ErrForbidden)
	content, allowed, err := store.ClaimedPushContent(t.Context(), delivery)
	require.NoError(t, err)
	require.False(t, allowed)
	require.Empty(t, content)
	confirmed, err := store.ConfirmReminder(t.Context(), sender, delivery.ID)
	require.NoError(t, err)
	require.False(t, confirmed)

	require.NoError(t, db.Exec(`UPDATE users SET is_active = TRUE WHERE id = 'alice'`).Error)
	_, err = svc.List(linked, ListFilter{})
	require.ErrorIs(t, err, ErrForbidden)
	var pending int64
	require.NoError(t, db.Model(&imaccount.PushDelivery{}).Count(&pending).Error)
	require.Zero(t, pending)
}

func TestLinkedIMAccountSharesOnlyOwnersTodos(t *testing.T) {
	svc, db, _ := setupTodos(t)
	require.NoError(t, db.Exec(`INSERT INTO im_channels (id, tenant_id, platform, mode, bot_identity, enabled)
		VALUES ('channel', 7, 'feishu', 'websocket', 'feishu:bot', TRUE)`).Error)
	for _, user := range []string{"alice", "bob"} {
		require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: user, Status: types.TenantMemberStatusActive}).Error)
	}
	store := imaccount.NewStore(db)
	web := todoContext(7, "alice")
	switchedWeb := todoContext(8, "alice")
	sender := imaccount.Sender{TenantID: 7, ChannelID: "channel", Platform: "feishu", BotIdentity: "feishu:bot", SenderID: "sender"}
	im := types.WithPrincipalAuthSource(types.WithPrincipal(types.WithCaller(t.Context(), types.Caller{TenantID: 7, UserID: "system-7"}),
		types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:feishu:sender"}), types.AuthSourceIM)
	_, err := svc.List(im, ListFilter{})
	require.ErrorIs(t, err, ErrForbidden)
	issued, err := store.Issue(web, sender.ChannelID)
	require.NoError(t, err)
	require.NoError(t, store.Consume(im, sender, issued.Code))
	linked, owner, err := store.Authorize(im, sender)
	require.NoError(t, err)
	require.Equal(t, "alice", owner)
	require.Equal(t, "system-7", types.CallerFromContext(linked).UserID)
	other := types.WithPrincipal(linked, types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:feishu:other"})
	_, err = svc.List(other, ListFilter{})
	require.ErrorIs(t, err, ErrForbidden)

	created, err := svc.Create(linked, CreateInput{Fields: Fields{Title: value("From Feishu")}})
	require.NoError(t, err)
	read, err := svc.Get(switchedWeb, created.ID)
	require.NoError(t, err)
	require.Equal(t, "From Feishu", read.Title)
	_, err = svc.Get(todoContext(7, "bob"), read.ID)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, svc.Delete(other, read.ID, read.Revision), ErrForbidden)
	updated, err := svc.Update(linked, read.ID, UpdateInput{Revision: read.Revision, Fields: Fields{Title: value("Edited in Feishu")}})
	require.NoError(t, err)
	read, err = svc.Get(web, updated.ID)
	require.NoError(t, err)
	require.Equal(t, "Edited in Feishu", read.Title)
	second, err := svc.Create(switchedWeb, CreateInput{Fields: Fields{Title: value("To delete")}})
	require.NoError(t, err)
	require.NoError(t, svc.Delete(linked, second.ID, second.Revision))
	_, err = svc.Get(web, second.ID)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, store.Revoke(web, sender.ChannelID))
	require.ErrorIs(t, svc.Delete(linked, read.ID, read.Revision), ErrForbidden)
	_, err = svc.Get(linked, read.ID)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = svc.Get(web, read.ID)
	require.NoError(t, err)
}

func TestTodoViewsUseLocalCalendarDate(t *testing.T) {
	svc, _, _ := setupTodos(t)
	ctx := todoContext(7, "alice")
	for _, date := range []string{"", "2026-12-02", "2026-12-03", "2026-12-04"} {
		_, err := svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Todo"), DueDate: value(date)}})
		require.NoError(t, err)
	}
	completed, err := svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Completed"), DueDate: value("2026-12-05")}})
	require.NoError(t, err)
	_, err = svc.Update(ctx, completed.ID, UpdateInput{Revision: completed.Revision, Status: value(Completed)})
	require.NoError(t, err)
	inbox, err := svc.List(ctx, ListFilter{View: "inbox"})
	require.NoError(t, err)
	var inboxDates []string
	for _, todo := range inbox {
		inboxDates = append(inboxDates, todo.DueDate)
	}
	require.ElementsMatch(t, []string{"", "2026-12-02", "2026-12-03", "2026-12-04"}, inboxDates)
	for view, dates := range map[string][]string{
		"today": {"2026-12-02", "2026-12-03"}, "upcoming": {"2026-12-04"},
	} {
		items, err := svc.List(ctx, ListFilter{View: view, Timezone: "America/Los_Angeles"})
		require.NoError(t, err)
		require.Len(t, items, len(dates))
		for index, date := range dates {
			require.Equal(t, date, items[index].DueDate)
		}
	}
	items, err := svc.List(ctx, ListFilter{View: "today", Timezone: "Asia/Shanghai", Offset: 2, Limit: 1})
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "2026-12-04", items[0].DueDate)
	_, err = svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Bad date"), DueDate: value("2026-02-29")}})
	require.ErrorAs(t, err, new(InvalidInput))
	_, err = svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Bad link"), SourceURL: value("javascript:alert(1)")}})
	require.ErrorAs(t, err, new(InvalidInput))
}

func TestTodoDeleteRequiresAccountOwnerAndCurrentRevision(t *testing.T) {
	svc, _, _ := setupTodos(t)
	ctx := todoContext(7, "alice")
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Delete this todo")}})
	require.NoError(t, err)
	updated, err := svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Fields: Fields{Title: value("Keep this edit")}})
	require.NoError(t, err)
	require.ErrorIs(t, svc.Delete(t.Context(), todo.ID, updated.Revision), ErrForbidden)
	require.ErrorAs(t, svc.Delete(ctx, todo.ID, 0), new(InvalidInput))
	require.ErrorIs(t, svc.Delete(ctx, "invalid-id", updated.Revision), ErrNotFound)
	for _, other := range []context.Context{todoContext(8, "bob"), todoContext(7, "bob")} {
		require.ErrorIs(t, svc.Delete(other, todo.ID, updated.Revision), ErrNotFound)
		require.ErrorIs(t, svc.Delete(other, todo.ID, todo.Revision), ErrNotFound)
	}
	require.ErrorIs(t, svc.Delete(ctx, todo.ID, todo.Revision), ErrConflict)
	stored, err := svc.Get(ctx, todo.ID)
	require.NoError(t, err)
	require.Equal(t, updated.Title, stored.Title)
	require.NoError(t, svc.Delete(ctx, todo.ID, updated.Revision))
	_, err = svc.Get(ctx, todo.ID)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, svc.Delete(ctx, todo.ID, updated.Revision), ErrNotFound)
}

func TestReminderSkipsTodoDeletedAfterSelection(t *testing.T) {
	svc, db, now := setupTodos(t)
	ctx := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive}).Error)
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Delete its reminder"), RemindAt: value(now.Format(time.RFC3339))}})
	require.NoError(t, err)
	selected := false
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:delete_selected_todo", func(query *gorm.DB) {
		items, ok := query.Statement.Dest.(*[]Todo)
		if !selected && ok && len(*items) == 1 && (*items)[0].ID == todo.ID {
			selected = true
			require.NoError(t, svc.Delete(ctx, todo.ID, todo.Revision))
		}
	}))
	require.NoError(t, svc.DeliverReminders(ctx))
	require.True(t, selected)
	require.NoError(t, svc.DeliverReminders(ctx))
	var count int64
	require.NoError(t, db.Model(&types.Notification{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestEnablingIMForSentReminderRequiresNewTime(t *testing.T) {
	svc, db, now := setupTodos(t)
	ctx := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{
		TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive,
	}).Error)
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{
		Title: value("Follow up"), RemindAt: value(now.Format(time.RFC3339)),
	}})
	require.NoError(t, err)
	require.NoError(t, svc.DeliverReminders(ctx))
	sent, err := svc.Get(ctx, todo.ID)
	require.NoError(t, err)
	require.NotNil(t, sent.ReminderSentAt)
	enabled := true
	enable := UpdateInput{Revision: todo.Revision, Fields: Fields{RemindViaIM: &enabled}}
	_, err = svc.Update(ctx, todo.ID, enable)
	require.ErrorAs(t, err, new(InvalidInput))
	enable.RemindAt = value(now.Add(time.Hour).Format(time.RFC3339))
	updated, err := svc.Update(ctx, todo.ID, enable)
	require.NoError(t, err)
	require.True(t, updated.RemindViaIM)
	require.Nil(t, updated.ReminderSentAt)
}

func TestReminderWorkerStopsOnCancellation(t *testing.T) {
	svc, _, _ := setupTodos(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := svc.StartReminderWorker(ctx)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reminder worker did not stop after cancellation")
	}
}

func TestReminderRescheduleCompletionAndDeduplication(t *testing.T) {
	svc, db, now := setupTodos(t)
	ctx := todoContext(7, "alice")
	firstTime := now.Add(1 * time.Minute).Format(time.RFC3339)
	newTime := now.Add(3 * time.Minute).Format(time.RFC3339)
	create := func(owner context.Context, title string) *Todo {
		todo, err := svc.Create(owner, CreateInput{Fields: Fields{Title: value(title), DueDate: value("2026-12-04"), RemindAt: &firstTime}})
		require.NoError(t, err)
		return todo
	}
	moved := create(ctx, "Moved")
	moved, err := svc.Update(ctx, moved.ID, UpdateInput{Revision: moved.Revision, Fields: Fields{DueDate: value("2026-12-05"), RemindAt: &newTime}})
	require.NoError(t, err)
	cleared := create(ctx, "Cleared")
	cleared, err = svc.Update(ctx, cleared.ID, UpdateInput{Revision: cleared.Revision, Fields: Fields{DueDate: value("2026-12-05")}})
	require.NoError(t, err)
	require.Nil(t, cleared.RemindAt)
	finished := create(ctx, "Finished")
	finished, err = svc.Update(ctx, finished.ID, UpdateInput{Revision: finished.Revision, Status: value(Completed)})
	require.NoError(t, err)
	require.Nil(t, finished.RemindAt)
	_, err = svc.Update(ctx, finished.ID, UpdateInput{Revision: finished.Revision, Status: value(Pending)})
	require.NoError(t, err)
	create(todoContext(7, "inactive"), "Inactive account")
	*now = now.Add(2 * time.Minute)
	require.NoError(t, svc.DeliverReminders(ctx))
	var notices []types.Notification
	require.NoError(t, db.Find(&notices).Error)
	require.Empty(t, notices)
	*now = now.Add(1 * time.Minute)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			instance := NewService(db)
			instance.now = svc.now
			if err := instance.DeliverReminders(ctx); err != nil {
				t.Errorf("deliver reminder: %v", err)
			}
		})
	}
	workers.Wait()
	require.NoError(t, svc.DeliverReminders(ctx))
	require.NoError(t, db.Find(&notices).Error)
	require.Len(t, notices, 1)
	require.Equal(t, moved.ID, notices[0].SourceID)
	require.Equal(t, "/platform/todos?todoId="+moved.ID, notices[0].Link)
	require.EqualValues(t, 7, notices[0].TenantID)
	require.Equal(t, "alice", notices[0].UserID)
	stored, err := svc.Get(ctx, moved.ID)
	require.NoError(t, err)
	require.Equal(t, moved.Revision, stored.Revision)
}

func TestReminderRetriesAfterNotificationInsertFailure(t *testing.T) {
	svc, db, now := setupTodos(t)
	ctx := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: "alice"}).Error)
	item, err := svc.Create(ctx, CreateInput{Fields: Fields{
		Title: value("Retry"), RemindAt: value(now.Format(time.RFC3339)),
	}})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_notice BEFORE INSERT ON notifications
		BEGIN SELECT RAISE(ABORT, 'notification insert failed'); END`).Error)
	require.Error(t, svc.DeliverReminders(ctx))
	stored, err := svc.Get(ctx, item.ID)
	require.NoError(t, err)
	require.Nil(t, stored.ReminderSentAt)
	require.NoError(t, db.Exec("DROP TRIGGER reject_notice").Error)
	require.NoError(t, svc.DeliverReminders(ctx))
	require.NoError(t, svc.DeliverReminders(ctx))
	var noticeCount int64
	require.NoError(t, db.Model(&types.Notification{}).Count(&noticeCount).Error)
	require.EqualValues(t, 1, noticeCount)
}
