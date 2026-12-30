package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type suggestionEventRepo struct {
	interfaces.MessageSuggestionRepository // 仅替换清理入口，其他方法不应被调用。

	deleted  []event.SessionEventData   // 删除会话实际传入的租户及会话，清空消息不走这里。
	batches  int                        // 会话批量删除调用次数，不含清空。
	messages []event.MessageDeletedData // 每次按消息清理的范围，按调用顺序记录。
	err      error                      // 模拟清理失败；nil 表示成功。
}

func (r *suggestionEventRepo) DeleteBySessionIDs(_ context.Context, tenantID uint64, ids []string) error {
	r.batches++
	for _, id := range ids {
		r.deleted = append(r.deleted, event.SessionEventData{
			SessionScope: event.SessionScope{TenantID: tenantID, SessionID: id},
		})
	}
	return r.err
}

func (r *suggestionEventRepo) DeleteByMessageIDs(_ context.Context, tenantID uint64, sessionID string, ids []string) error {
	r.messages = append(r.messages, event.MessageDeletedData{TenantID: tenantID, SessionID: sessionID, MessageIDs: ids})
	return r.err
}

func TestMessageSuggestionSessionEvents(t *testing.T) {
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	repo := &suggestionEventRepo{}
	RegisterEvents(&messageSuggestionService{repo: repo, events: events})

	sessions, db := newTestSessionService(t)
	messageRepo := &sessionEventMessageRepo{ids: []string{"m1", "m2"}, err: context.Canceled}
	sessions.events = events
	sessions.messageRepo = messageRepo
	sessions.webSearchStateRepo = deleteForkWebSearchState{}
	messages := &messageService{sessionRepo: sessions.sessionRepo, messageRepo: messageRepo, events: events}
	first := &types.Session{TenantID: 7, UserID: "alice"}
	second := &types.Session{TenantID: 8, UserID: "bob"}
	require.NoError(t, db.Create(first).Error)
	require.NoError(t, db.Create(second).Error)

	ctx := testSessionScopeContext(first.TenantID, first.UserID)
	cleared := event.SessionEventData{SessionScope: event.SessionScope{TenantID: first.TenantID, SessionID: first.ID}}
	events.Session.Created.EmitAfterCommit(ctx, cleared)
	events.Session.Updated.EmitAfterCommit(ctx, cleared)
	require.ErrorIs(t, messages.ClearSessionMessages(ctx, first.ID), context.Canceled)
	require.Empty(t, repo.deleted)
	require.Empty(t, repo.messages)

	// 清理建议失败不影响已提交的清空和删除操作。
	messageRepo.err = nil
	repo.err = context.DeadlineExceeded
	require.NoError(t, messages.ClearSessionMessages(ctx, first.ID))
	require.Equal(t, []event.MessageDeletedData{{
		TenantID: first.TenantID, SessionID: first.ID, MessageIDs: messageRepo.ids,
	}}, repo.messages)
	require.Zero(t, repo.batches)

	ctx = testSessionScopeContext(second.TenantID, second.UserID)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_delete BEFORE UPDATE OF deleted_at ON sessions
		BEGIN SELECT RAISE(ABORT, 'delete failed'); END`).Error)
	require.ErrorContains(t, sessions.DeleteSession(ctx, second.ID), "delete failed")
	require.Empty(t, repo.deleted)

	require.NoError(t, db.Exec(`DROP TRIGGER fail_delete`).Error)
	require.NoError(t, sessions.DeleteSession(ctx, second.ID))
	require.ErrorIs(t, db.First(&types.Session{}, "id = ?", second.ID).Error, gorm.ErrRecordNotFound)
	require.Equal(t, []event.SessionEventData{
		{SessionScope: event.SessionScope{TenantID: second.TenantID, SessionID: second.ID}},
	}, repo.deleted)
}

func TestMessageSuggestionClearPreservesSkippedAndNewMessages(t *testing.T) {
	sessions, db := newTestSessionService(t)
	require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageSuggestionSet{}))
	session := &types.Session{TenantID: 1, UserID: "alice"}
	require.NoError(t, db.Create(session).Error)
	for _, id := range []string{"removed", "kept"} {
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
			ID: id, SessionID: session.ID, Role: "assistant",
		}).Error)
	}
	require.NoError(t, db.Exec(`CREATE TRIGGER partial_clear BEFORE UPDATE OF deleted_at ON messages
		WHEN OLD.id = 'kept' BEGIN SELECT RAISE(IGNORE); END`).Error)
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	var cleared event.MessageDeletedData
	events.Session.MessageCleared.On(func(_ context.Context, data event.MessageDeletedData) error {
		cleared = data
		return nil
	})
	svc := messageService{sessionRepo: sessions.sessionRepo, messageRepo: repository.NewMessageRepository(db), events: events}
	require.NoError(t, svc.ClearSessionMessages(testSessionScopeContext(1, "alice"), session.ID))
	require.Equal(t, []string{"removed"}, cleared.MessageIDs)

	// 在清空提交后、订阅者处理前，原会话又有了新消息和建议。
	newMessage := &types.Message{SessionID: session.ID, Role: "assistant"}
	require.NoError(t, db.Create(newMessage).Error)
	for _, id := range []string{"removed", "kept", newMessage.ID} {
		require.NoError(t, db.Create(&types.MessageSuggestionSet{
			TenantID: 1, SessionID: session.ID, AssistantMessageID: id,
		}).Error)
	}
	suggestions := messageSuggestionService{repo: repository.NewMessageSuggestionRepository(db)}
	require.NoError(t, suggestions.clearMessageSuggestions(t.Context(), cleared))
	var kept []string
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Pluck("assistant_message_id", &kept).Error)
	require.ElementsMatch(t, []string{"kept", newMessage.ID}, kept)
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
		{TenantID: 1, UserID: "alice"},
	}
	require.NoError(t, db.Create(&rows).Error)
	ctx := testSessionScopeContext(1, "alice")
	deleted, err := sessions.BatchDeleteSessions(ctx, []string{rows[0].ID, rows[0].ID, rows[2].ID, rows[3].ID})
	require.NoError(t, err)
	require.Equal(t, []string{rows[0].ID}, deleted)
	require.Equal(t, []event.SessionEventData{
		{SessionScope: event.SessionScope{TenantID: 1, SessionID: rows[0].ID}},
	}, repo.deleted)
	_, err = sessions.DeleteAllSessions(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, repo.batches)
	require.ElementsMatch(t, []event.SessionEventData{
		{SessionScope: event.SessionScope{TenantID: 1, SessionID: rows[1].ID}},
		{SessionScope: event.SessionScope{TenantID: 1, SessionID: rows[4].ID}},
	}, repo.deleted[1:])
}

func TestMessageSuggestionRejectsMixedSessionBatch(t *testing.T) {
	repo := &suggestionEventRepo{}
	svc := &messageSuggestionService{repo: repo}
	first := event.SessionEventData{SessionScope: event.SessionScope{TenantID: 1, OwnerID: "alice", SessionID: "a"}}
	for _, other := range []event.SessionEventData{
		{SessionScope: event.SessionScope{TenantID: 2, OwnerID: "alice", SessionID: "b"}},
		{SessionScope: event.SessionScope{TenantID: 1, OwnerID: "bob", SessionID: "b"}},
	} {
		require.Error(t, svc.clearDeletedSessionSuggestions(t.Context(), []event.SessionEventData{first, other}))
	}
	require.NoError(t, svc.clearDeletedSessionSuggestions(t.Context(), nil))
	require.Zero(t, repo.batches)
}

func TestMessageSuggestionSingleDeleteRequiresAffectedRow(t *testing.T) {
	sessions, db := newTestSessionService(t)
	require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))
	session := &types.Session{TenantID: 7, UserID: "alice"}
	require.NoError(t, db.Create(session).Error)
	msg := &types.Message{SessionID: session.ID, Role: "assistant"}
	require.NoError(t, db.Create(msg).Error)
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	repo := &suggestionEventRepo{err: context.DeadlineExceeded}
	RegisterEvents(&messageSuggestionService{repo: repo, events: events})
	messages := &messageService{
		sessionRepo: sessions.sessionRepo,
		messageRepo: repository.NewMessageRepository(db),
		events:      events,
	}
	ctx := testSessionScopeContext(session.TenantID, "")
	var received []event.MessageDeletedData
	events.Message.Deleted.On(func(_ context.Context, data event.MessageDeletedData) error {
		received = append(received, data)
		return nil
	})

	// 消息存在但写入零命中，不能据请求参数清理建议。
	require.NoError(t, db.Exec(`CREATE TRIGGER no_match BEFORE UPDATE OF deleted_at ON messages
		BEGIN SELECT RAISE(IGNORE); END`).Error)
	require.ErrorIs(t, messages.DeleteMessage(ctx, session.ID, msg.ID), gorm.ErrRecordNotFound)
	require.Empty(t, repo.messages)
	require.Empty(t, received)
	require.NoError(t, db.Exec(`DROP TRIGGER no_match`).Error)
	require.NoError(t, messages.DeleteMessage(ctx, session.ID, msg.ID))
	require.ErrorIs(t, messages.DeleteMessage(ctx, session.ID, msg.ID), gorm.ErrRecordNotFound)
	want := event.MessageDeletedData{TenantID: 7, SessionID: session.ID, MessageIDs: []string{msg.ID}}
	require.Equal(t, []event.MessageDeletedData{want}, repo.messages)
	want.OwnerID = "alice"
	require.Equal(t, []event.MessageDeletedData{want}, received)
	require.Empty(t, repo.deleted)
}

func TestMessageSuggestionRewindPublishesOnlyCommittedTail(t *testing.T) {
	turn := rewindCompletedTurn("u-1", "a-1", "sbx-1", rewindSHA1, 0)
	later := rewindCompletedTurn("u-2", "a-2", "sbx-1", rewindSHA2, 10*time.Second)
	svc, msgs := newRewindFixture(t, nil, append(turn, later...))
	repo := &suggestionEventRepo{err: context.DeadlineExceeded}
	RegisterEvents(&messageSuggestionService{repo: repo, events: svc.events})
	streams := &fakeRewindStream{}
	svc.liveRuns = streams

	msgs.deleteFromFailTimes = rewindDeleteAttempts
	_, err := svc.Rewind(t.Context(), 1, "u1", "src", "a-1")
	require.Error(t, err)
	require.Empty(t, repo.messages)

	msgs.deleteFromFailTimes = 1
	_, err = svc.Rewind(t.Context(), 1, "u1", "src", "a-1")
	require.NoError(t, err)
	require.Equal(t, []string{"u-2", "a-2"}, streams.dropped)

	// 再次回退到末尾没有命中，不重复发信号。
	_, err = svc.Rewind(t.Context(), 1, "u1", "src", "a-1")
	require.NoError(t, err)
	require.Equal(t, []event.MessageDeletedData{
		{TenantID: 1, SessionID: "src", MessageIDs: []string{"u-2", "a-2"}},
	}, repo.messages)
	require.Empty(t, repo.deleted)
}
