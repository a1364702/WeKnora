package repository

import (
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestDeleteMessagesBySessionIDReturnsOnlyAffectedKnowledge(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := t.Context()
	for _, id := range []string{"first", "second", "old", "skip", "empty", "null"} {
		seedMessage(t, db, id, "s", "assistant", time.Now())
	}
	seedMessage(t, db, "other", "other-session", "assistant", time.Now())
	require.NoError(t, db.Exec(`UPDATE messages SET knowledge_id = 'k-' || id WHERE id <> 'empty'`).Error)
	require.NoError(t, db.Exec(`UPDATE messages SET knowledge_id = NULL WHERE id = 'null'`).Error)
	knowledgeID, err := repo.DeleteMessage(ctx, "s", "old")
	require.NoError(t, err)
	require.Equal(t, "k-old", knowledgeID)
	// 预读能看到 skip，但软删除实际跳过它，不能把它的知识交给清理方。
	require.NoError(t, db.Exec(`CREATE TRIGGER skip_message BEFORE UPDATE OF deleted_at ON messages
		WHEN OLD.id = 'skip' BEGIN SELECT RAISE(IGNORE); END`).Error)

	messages, ids, err := repo.DeleteMessagesBySessionID(ctx, "s")
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"first", "second", "empty", "null"}, messages)
	require.ElementsMatch(t, []string{"k-first", "k-second"}, ids)
	require.Equal(t, []string{"skip"}, remainingMessageIDs(t, db, "s"))
	require.Equal(t, []string{"other"}, remainingMessageIDs(t, db, "other-session"))
	remaining, err := repo.GetKnowledgeIDsBySessionIDs(ctx, []string{"s", "other-session"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"k-skip", "k-other"}, remaining)
	messages, ids, err = repo.DeleteMessagesBySessionID(ctx, "s")
	require.NoError(t, err)
	require.Empty(t, messages)
	require.Empty(t, ids)
	for _, id := range []string{"skip", "old", "other", ""} {
		knowledgeID, err := repo.DeleteMessage(ctx, "s", id)
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		require.Empty(t, knowledgeID)
	}
}

func TestDeleteMessagesBySessionIDDiscardsIDsOnCommitFailure(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	seedMessage(t, db, "m", "s", "assistant", time.Now())
	require.NoError(t, db.Exec(`UPDATE messages SET knowledge_id = 'k'`).Error)
	// 延迟外键约束让 RETURNING 先产生结果，到事务提交时才失败。
	require.NoError(t, db.Exec(`PRAGMA foreign_keys = ON`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE refs (id TEXT REFERENCES messages(id) DEFERRABLE INITIALLY DEFERRED)`).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_commit AFTER UPDATE OF deleted_at ON messages
		BEGIN INSERT INTO refs VALUES ('missing'); END`).Error)

	messages, ids, err := repo.DeleteMessagesBySessionID(t.Context(), "s")
	require.ErrorContains(t, err, "FOREIGN KEY")
	require.Nil(t, messages)
	require.Nil(t, ids)
	knowledgeID, err := repo.DeleteMessage(t.Context(), "s", "m")
	require.ErrorContains(t, err, "FOREIGN KEY")
	require.Empty(t, knowledgeID)
	require.Equal(t, []string{"m"}, remainingMessageIDs(t, db, "s"))
}

func TestMessageKnowledgeBindingAndLastReference(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	ctx := t.Context()
	require.NoError(t, db.AutoMigrate(&types.Session{}))
	session := &types.Session{TenantID: 7}
	require.NoError(t, db.Create(session).Error)
	seedMessage(t, db, "m", session.ID, "assistant", time.Now())
	seedMessage(t, db, "other", "other-session", "assistant", time.Now())
	require.NoError(t, db.Exec(`UPDATE messages SET knowledge_id = NULL WHERE id = 'm'`).Error)

	discard, err := repo.UpdateMessageKnowledgeID(ctx, 8, session.ID, "m", "foreign")
	require.NoError(t, err)
	require.True(t, discard)
	discard, err = repo.UpdateMessageKnowledgeID(ctx, 7, session.ID, "other", "wrong-session")
	require.NoError(t, err)
	require.True(t, discard)
	for range 2 {
		discard, err = repo.UpdateMessageKnowledgeID(ctx, 7, session.ID, "m", "k")
		require.NoError(t, err)
		require.False(t, discard, "重复写回不能回收仍被引用的知识")
	}
	discard, err = repo.UpdateMessageKnowledgeID(ctx, 7, session.ID, "m", "duplicate")
	require.NoError(t, err)
	require.True(t, discard, "后到的索引不能覆盖先提交的引用")
	require.NoError(t, db.Exec(`UPDATE messages SET knowledge_id = 'k' WHERE id = 'other'`).Error)
	id, err := repo.DeleteMessage(ctx, session.ID, "m")
	require.NoError(t, err)
	require.Empty(t, id)
	discard, err = repo.UpdateMessageKnowledgeID(ctx, 7, session.ID, "m", "k")
	require.NoError(t, err)
	require.False(t, discard, "另一消息仍引用时不补偿")
	_, ids, err := repo.DeleteMessagesBySessionID(ctx, "other-session")
	require.NoError(t, err)
	require.Equal(t, []string{"k"}, ids)
}

func TestUpdateMessageKnowledgeIDPostgresLocksSessionUntilCommit(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	// 即使写回未命中且没有查到引用，也不能在提交结果不明时发出补偿许可。
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "messages" .*SELECT "id" FROM "sessions" .*"sessions"\."deleted_at" IS NULL FOR UPDATE.*"messages"\."deleted_at" IS NULL`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT DISTINCT .* FROM "messages"`).WillReturnRows(sqlmock.NewRows([]string{"knowledge_id"}))
	mock.ExpectCommit().WillReturnError(gorm.ErrInvalidTransaction)
	discard, err := NewMessageRepository(db).UpdateMessageKnowledgeID(t.Context(), 7, "s", "m", "k")
	require.ErrorIs(t, err, gorm.ErrInvalidTransaction)
	require.False(t, discard)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteMessagesFromRollsBackMismatchedRows(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	at := time.Now().UTC()
	seedMessage(t, db, "a", "s", "user", at)
	seedMessage(t, db, "b", "s", "assistant", at)
	require.NoError(t, db.Exec(`CREATE TRIGGER skip_message BEFORE UPDATE OF deleted_at ON messages
		WHEN OLD.id = 'b' BEGIN SELECT RAISE(IGNORE); END`).Error)

	deleted, err := repo.DeleteMessagesFrom(t.Context(), "s", at, "a", true)
	require.Error(t, err)
	require.Nil(t, deleted)
	require.Equal(t, []string{"a", "b"}, remainingMessageIDs(t, db, "s"))
}

func TestMessageSuggestionFinishRequiresLiveLease(t *testing.T) {
	_, db := newMessageRepositoryForForkTest(t)
	ctx := t.Context()
	require.NoError(t, db.AutoMigrate(&types.Session{}, &types.MessageSuggestionSet{}))
	session := &types.Session{TenantID: 7}
	require.NoError(t, db.Create(session).Error)
	seedMessage(t, db, "msg", session.ID, "assistant", time.Now())
	repo := NewMessageSuggestionRepository(db)
	candidate := types.MessageSuggestionSet{TenantID: 7, SessionID: session.ID, AssistantMessageID: "msg"}
	set, acquired, err := repo.AcquireGeneration(ctx, &candidate, false)
	require.NoError(t, err)
	require.True(t, acquired)
	set.Status = types.SuggestionStatusReady
	stale := *set
	older := set.LeaseUntil.Add(-time.Minute)
	stale.LeaseUntil = &older
	require.ErrorIs(t, repo.FinishGeneration(ctx, &stale), gorm.ErrRecordNotFound)
	// 同一租约自然过期，即使没有其他任务接手也不能提交。
	expired := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Where("id = ?", set.ID).Update("lease_until", expired).Error)
	stale.LeaseUntil = &expired
	require.ErrorIs(t, repo.FinishGeneration(ctx, &stale), gorm.ErrRecordNotFound)
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Where("id = ?", set.ID).Update("lease_until", set.LeaseUntil).Error)
	late := *set
	require.NoError(t, repo.FinishGeneration(ctx, set))
	require.Nil(t, set.LeaseUntil)
	require.ErrorIs(t, repo.FinishGeneration(ctx, &late), gorm.ErrRecordNotFound)

	// 模型返回前消息及建议已删除。迟到的更新和重试都不能重建记录。
	require.NoError(t, db.Where("id = ?", "msg").Delete(&types.Message{}).Error)
	require.NoError(t, repo.DeleteByMessageIDs(ctx, 7, session.ID, []string{"msg"}))
	require.ErrorIs(t, repo.FinishGeneration(ctx, &late), gorm.ErrRecordNotFound)
	_, acquired, err = repo.AcquireGeneration(ctx, &late, true)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.False(t, acquired)
	_, err = repo.GetByID(ctx, 7, session.ID, late.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestMessageSuggestionDeleteScope(t *testing.T) {
	_, db := newMessageRepositoryForForkTest(t)
	require.NoError(t, db.AutoMigrate(&types.MessageSuggestionSet{}))
	rows := []types.MessageSuggestionSet{
		{ID: "a", TenantID: 1, SessionID: "s", AssistantMessageID: "m"},
		{ID: "b", TenantID: 1, SessionID: "s", AssistantMessageID: "n"},
		{ID: "keep", TenantID: 1, SessionID: "s", AssistantMessageID: "keep"},
		{ID: "second", TenantID: 1, SessionID: "s2", AssistantMessageID: "m"},
		{ID: "third", TenantID: 1, SessionID: "s3", AssistantMessageID: "m"},
		{ID: "tenant", TenantID: 2, SessionID: "s", AssistantMessageID: "m"},
	}
	require.NoError(t, db.Create(&rows).Error)
	repo := NewMessageSuggestionRepository(db)
	ctx := t.Context()
	require.NoError(t, repo.DeleteBySessionIDs(ctx, 1, nil))
	require.NoError(t, repo.DeleteByMessageIDs(ctx, 1, "s", nil))
	require.NoError(t, repo.DeleteByMessageIDs(ctx, 1, "s", []string{"m", "n"}))
	var ids []string
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Pluck("id", &ids).Error)
	require.ElementsMatch(t, []string{"keep", "second", "third", "tenant"}, ids)

	require.NoError(t, repo.DeleteBySessionIDs(ctx, 1, []string{"s", "s2"}))
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Pluck("id", &ids).Error)
	require.ElementsMatch(t, []string{"third", "tenant"}, ids)

	// 前一批失败必须上报，但不能漏掉下一批已提交的会话。
	require.NoError(t, db.Create(&types.MessageSuggestionSet{ID: "bad", TenantID: 1, SessionID: "fail"}).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_batch BEFORE DELETE ON message_suggestion_sets
		WHEN OLD.id = 'bad' BEGIN SELECT RAISE(ABORT, 'batch failed'); END`).Error)
	sessionIDs := make([]string, suggestionDeleteBatchSize+1)
	sessionIDs[0], sessionIDs[suggestionDeleteBatchSize] = "fail", "s3"
	require.ErrorContains(t, repo.DeleteBySessionIDs(ctx, 1, sessionIDs), "batch failed")
	require.NoError(t, db.Model(&types.MessageSuggestionSet{}).Pluck("id", &ids).Error)
	require.ElementsMatch(t, []string{"bad", "tenant"}, ids)
}
