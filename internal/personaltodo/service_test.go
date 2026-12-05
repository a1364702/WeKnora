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
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "todos.db")+"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	up, err := os.ReadFile("../../migrations/sqlite/000054_personal_todos.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	require.NoError(t, db.AutoMigrate(&types.TenantMember{}, &types.Notification{}))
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
	retry, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, todo.ID, retry.ID)
	for _, other := range []context.Context{todoContext(8, "alice"), todoContext(7, "bob")} {
		_, err := svc.Get(other, todo.ID)
		require.ErrorIs(t, err, ErrNotFound)
		_, err = svc.Update(other, todo.ID, UpdateInput{Revision: 1, Status: value(Completed)})
		require.ErrorIs(t, err, ErrNotFound)
		items, err := svc.List(other, ListFilter{})
		require.NoError(t, err)
		require.Empty(t, items)
		separate, err := svc.Create(other, input)
		require.NoError(t, err)
		require.NotEqual(t, todo.ID, separate.ID)
	}
	im := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalIMUser, ID: "alice"})
	automation := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"})
	for _, forbidden := range []context.Context{context.Background(), im, automation} {
		_, err := svc.List(forbidden, ListFilter{})
		require.ErrorIs(t, err, ErrForbidden)
	}
	sameCaller, err := svc.Get(types.WithExecutionTenant(ctx, 8), todo.ID)
	require.NoError(t, err)
	require.Equal(t, todo.ID, sameCaller.ID)
	updated, err := svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Status: value(Completed)})
	require.NoError(t, err)
	require.EqualValues(t, 2, updated.Revision)
	_, err = svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Fields: Fields{Title: value("Stale change")}})
	require.ErrorIs(t, err, ErrConflict)
	stored, err := svc.Get(ctx, todo.ID)
	require.NoError(t, err)
	require.Equal(t, Completed, stored.Status)
	require.Equal(t, todo.Title, stored.Title)
}

func TestLinkedIMAccountSharesOnlyOwnersTodos(t *testing.T) {
	svc, db, _ := setupTodos(t)
	require.NoError(t, db.Exec(`CREATE TABLE im_channels (id TEXT, tenant_id BIGINT, platform TEXT,
		mode TEXT, bot_identity TEXT, enabled BOOLEAN, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO im_channels VALUES ('channel', 7, 'feishu', 'websocket', 'feishu:bot', TRUE, NULL)`).Error)
	migration, err := os.ReadFile("../../migrations/sqlite/000056_im_account_links.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
	for _, user := range []string{"alice", "bob"} {
		require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: user, Status: types.TenantMemberStatusActive}).Error)
	}
	store := imaccount.NewStore(db)
	web := todoContext(7, "alice")
	sender := imaccount.Sender{TenantID: 7, ChannelID: "channel", Platform: "feishu", BotIdentity: "feishu:bot", SenderID: "sender"}
	im := types.WithPrincipalAuthSource(types.WithPrincipal(types.WithCaller(t.Context(), types.Caller{TenantID: 7, UserID: "system-7"}),
		types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:feishu:sender"}), types.AuthSourceIM)
	_, err = svc.List(im, ListFilter{})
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

	queue := &imaccount.Confirmations{}
	var code string
	linked = imaccount.WithConfirmations(linked, queue, "agent-a", func(_ context.Context, key, _ string) error { code = key; return nil })
	var created *Todo
	require.NoError(t, imaccount.StageChange(linked, "create", "add a task", func(ctx context.Context) error {
		var err error
		created, err = svc.Create(ctx, CreateInput{Fields: Fields{Title: value("From Feishu")}})
		return err
	}))
	require.Nil(t, created)
	allow := func(tool string) bool { return tool == "create" }
	require.ErrorIs(t, queue.Resolve(other, code, true, allow), imaccount.ErrConfirmation)
	require.NoError(t, queue.Resolve(linked, code, true, allow))
	require.ErrorIs(t, queue.Resolve(linked, code, true, allow), imaccount.ErrConfirmation)
	read, err := svc.Get(web, created.ID)
	require.NoError(t, err)
	require.Equal(t, "From Feishu", read.Title)
	_, err = svc.Get(todoContext(7, "bob"), read.ID)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, imaccount.StageChange(linked, "delete", "delete a task", func(ctx context.Context) error {
		return svc.Delete(ctx, read.ID, read.Revision)
	}))
	reassigned := imaccount.WithConfirmations(linked, queue, "agent-b", nil)
	require.ErrorIs(t, queue.Resolve(reassigned, code, true, func(string) bool { return true }), imaccount.ErrConfirmation)
	require.NoError(t, imaccount.StageChange(linked, "delete", "delete a task", func(ctx context.Context) error {
		return svc.Delete(ctx, read.ID, read.Revision)
	}))
	require.NoError(t, store.Revoke(web, sender.ChannelID))
	require.ErrorIs(t, queue.Resolve(linked, code, true, func(string) bool { return true }), imaccount.ErrForbidden)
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
	for view, dates := range map[string][]string{
		"inbox": {""}, "today": {"2026-12-02", "2026-12-03"}, "upcoming": {"2026-12-04"},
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

func TestTodoDeleteRequiresOwnerTenantAndCurrentRevision(t *testing.T) {
	svc, _, _ := setupTodos(t)
	ctx := todoContext(7, "alice")
	todo, err := svc.Create(ctx, CreateInput{Fields: Fields{Title: value("Delete this todo")}})
	require.NoError(t, err)
	updated, err := svc.Update(ctx, todo.ID, UpdateInput{Revision: todo.Revision, Fields: Fields{Title: value("Keep this edit")}})
	require.NoError(t, err)
	require.ErrorIs(t, svc.Delete(t.Context(), todo.ID, updated.Revision), ErrForbidden)
	require.ErrorAs(t, svc.Delete(ctx, todo.ID, 0), new(InvalidInput))
	require.ErrorIs(t, svc.Delete(ctx, "invalid-id", updated.Revision), ErrNotFound)
	for _, other := range []context.Context{todoContext(8, "alice"), todoContext(7, "bob")} {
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

func TestReminderRescheduleCompletionAndDeduplication(t *testing.T) {
	svc, db, now := setupTodos(t)
	ctx := todoContext(7, "alice")
	require.NoError(t, db.Create(&types.TenantMember{TenantID: 7, UserID: "alice", Status: types.TenantMemberStatusActive}).Error)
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
	create(todoContext(7, "no-membership"), "Not visible")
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
