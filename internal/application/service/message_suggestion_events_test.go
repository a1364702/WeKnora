package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type suggestionEventRepo struct {
	interfaces.MessageSuggestionRepository
	deleted []event.SessionEventData
	err     error
}

func (r *suggestionEventRepo) DeleteBySessionID(_ context.Context, tenantID uint64, sessionID string) error {
	r.deleted = append(r.deleted, event.SessionEventData{TenantID: tenantID, SessionID: sessionID})
	return r.err
}

func TestMessageSuggestionSessionEvents(t *testing.T) {
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	repo := &suggestionEventRepo{}
	RegisterEvents(&messageSuggestionService{repo: repo, events: events})

	sessions, db := newTestSessionService(t)
	messageRepo := &sessionEventMessageRepo{err: context.Canceled}
	sessions.events = events
	sessions.messageRepo = messageRepo
	sessions.webSearchStateRepo = deleteForkWebSearchState{}
	messages := &messageService{sessionRepo: sessions.sessionRepo, messageRepo: messageRepo, events: events}
	first := &types.Session{TenantID: 7, UserID: "alice"}
	second := &types.Session{TenantID: 8, UserID: "bob"}
	require.NoError(t, db.Create(first).Error)
	require.NoError(t, db.Create(second).Error)

	ctx := testSessionScopeContext(first.TenantID, first.UserID)
	cleared := event.SessionEventData{TenantID: first.TenantID, SessionID: first.ID}
	events.Session.Created.EmitAfterCommit(ctx, cleared)
	events.Session.Updated.EmitAfterCommit(ctx, cleared)
	require.ErrorIs(t, messages.ClearSessionMessages(ctx, first.ID), context.Canceled)
	require.Empty(t, repo.deleted)

	// 清理建议失败不影响已提交的清空和删除操作。
	messageRepo.err = nil
	repo.err = context.DeadlineExceeded
	require.NoError(t, messages.ClearSessionMessages(ctx, first.ID))
	require.Equal(t, []event.SessionEventData{cleared}, repo.deleted)

	ctx = testSessionScopeContext(second.TenantID, second.UserID)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_delete BEFORE UPDATE OF deleted_at ON sessions
		BEGIN SELECT RAISE(ABORT, 'delete failed'); END`).Error)
	require.ErrorContains(t, sessions.DeleteSession(ctx, second.ID), "delete failed")
	require.Equal(t, []event.SessionEventData{cleared}, repo.deleted)

	require.NoError(t, db.Exec(`DROP TRIGGER fail_delete`).Error)
	require.NoError(t, sessions.DeleteSession(ctx, second.ID))
	require.ErrorIs(t, db.First(&types.Session{}, "id = ?", second.ID).Error, gorm.ErrRecordNotFound)
	require.Equal(t, []event.SessionEventData{
		cleared,
		{TenantID: second.TenantID, SessionID: second.ID},
	}, repo.deleted)
}

func TestMessageSuggestionCleanupForCommittedSessions(t *testing.T) {
	sessions, db, _ := newSessionServiceForForkDeleteTest(t)
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	sessions.events = events
	repo := &suggestionEventRepo{}
	RegisterEvents(&messageSuggestionService{repo: repo, events: events})
	rows := []types.Session{
		{TenantID: 1, UserID: "alice"},
		{TenantID: 1, UserID: "alice"},
		{TenantID: 1, UserID: "bob"},
		{TenantID: 2, UserID: "alice"},
	}
	require.NoError(t, db.Create(&rows).Error)
	ctx := testSessionScopeContext(1, "alice")
	require.NoError(t, sessions.BatchDeleteSessions(ctx, []string{rows[0].ID, rows[0].ID, rows[2].ID, rows[3].ID}))
	require.Equal(t, []event.SessionEventData{{TenantID: 1, SessionID: rows[0].ID}}, repo.deleted)
	require.NoError(t, sessions.DeleteAllSessions(ctx))
	require.Equal(t, []event.SessionEventData{
		{TenantID: 1, SessionID: rows[0].ID},
		{TenantID: 1, SessionID: rows[1].ID},
	}, repo.deleted)
}
