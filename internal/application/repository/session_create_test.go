package repository

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/database"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSessionCreateOnce(t *testing.T) {
	userStatusBackends(t, func(t *testing.T, db *gorm.DB) {
		require.NoError(t, db.AutoMigrate(&types.Session{}, &testIMChannelSession{}))
		migration := "../../../migrations/sqlite/000067_session_create_requests"
		if db.Name() == "postgres" {
			migration = "../../../migrations/versioned/000152_session_create_requests"
		}
		up, err := os.ReadFile(migration + ".up.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(up)).Error)
		t.Run("replay", func(t *testing.T) { testSessionCreateReplay(t, db) })
		t.Run("scope", func(t *testing.T) { testSessionCreateScope(t, db) })
		t.Run("delete", func(t *testing.T) { testSessionCreateDelete(t, db) })
		t.Run("concurrent", func(t *testing.T) { testSessionCreateConcurrent(t, db) })
		down, err := os.ReadFile(migration + ".down.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(down)).Error)
		require.False(t, db.Migrator().HasTable("session_create_requests"))
		// 撤回迁移后不能遗留引用回执表的触发器，旧接口仍须独立工作。
		legacy, err := NewSessionRepository(db).Create(t.Context(), &types.Session{TenantID: 1})
		require.NoError(t, err)
		require.NoError(t, db.Delete(legacy).Error)
		require.NoError(t, db.Unscoped().Delete(legacy).Error)
	})
}

func testSessionCreateReplay(t *testing.T, db *gorm.DB) {
	ctx, repo, key := t.Context(), NewSessionRepository(db), uuid.NewString()
	input := types.Session{
		TenantID: 1, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb,
		Title: "a", Description: "bc", HostWorkspaceDir: "/private/project",
	}
	first, inserted, err := repo.CreateOnce(ctx, &input, key)
	require.NoError(t, err)
	require.True(t, inserted)
	require.NotEmpty(t, first.ID)
	require.EqualValues(t, 1, first.Version)
	require.False(t, first.CreatedAt.IsZero())
	require.Equal(t, first.CreatedAt, first.UpdatedAt)
	var digest string
	require.NoError(t, db.Table("session_create_requests").Where("session_id = ?", first.ID).Pluck("request_hash", &digest).Error)
	require.Regexp(t, "^[0-9a-f]{64}$", digest)

	require.NoError(t, db.Model(&types.Session{}).Where("id = ?", first.ID).Updates(map[string]any{
		"title": "new", "description": "private", "version": 4, "title_manual": true,
		"is_pinned": true, "pinned_at": time.Now(), "sandbox_config_id": "secret", "project_id": "project",
	}).Error)
	input.SandboxConfigID = "not a creation field"
	replay, inserted, err := repo.CreateOnce(ctx, &input, key)
	require.NoError(t, err)
	require.False(t, inserted)
	require.Equal(t, first, replay)
	for _, change := range []func(*types.Session){
		func(s *types.Session) { s.Title = "a " },
		func(s *types.Session) { s.Description = "" },
		func(s *types.Session) { s.Title, s.Description = "ab", "c" },
		func(s *types.Session) { s.HostWorkspaceDir = "/other" },
	} {
		other := input
		change(&other)
		row, inserted, err := repo.CreateOnce(ctx, &other, key)
		require.ErrorIs(t, err, apperrors.ErrSessionCreateConflict)
		require.Nil(t, row)
		require.False(t, inserted)
	}
	for _, other := range []types.Session{
		{TenantID: 1, UserID: "bob", OwnerAuthSource: types.AuthSourceWeb},
		{TenantID: 2, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb},
	} {
		row, inserted, err := repo.CreateOnce(ctx, &other, key)
		require.NoError(t, err)
		require.True(t, inserted)
		require.NotEqual(t, first.ID, row.ID)
	}
	stored, err := repo.Get(ctx, 1, "alice", first.ID)
	require.NoError(t, err)
	require.Equal(t, "new", stored.Title)
	require.EqualValues(t, 4, stored.Version)
}

func testSessionCreateScope(t *testing.T, db *gorm.DB) {
	ctx, repo := t.Context(), NewSessionRepository(db)
	input := types.Session{TenantID: 1, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb}
	deny := func(s *types.Session, key string) {
		t.Helper()
		row, inserted, err := repo.CreateOnce(ctx, s, key)
		require.ErrorIs(t, err, apperrors.ErrSessionNotFound)
		require.False(t, inserted)
		require.Nil(t, row)
	}
	for _, change := range []func(*types.Session){
		func(s *types.Session) { s.TenantID = 0 },
		func(s *types.Session) { s.UserID = "" },
		func(s *types.Session) { s.UserID = types.SessionOwnerAPITenantKeyPrefix + "1:2" },
		func(s *types.Session) { s.OwnerAuthSource = types.AuthSourceInternal },
		func(s *types.Session) { s.Kind = types.SessionKindAssistant },
		func(s *types.Session) { s.Description = types.EmbedSessionMarkerPrefix + "id" },
		func(s *types.Session) { s.Description = "embed-channel:id" }, // 列表 LIKE 中的下划线匹配单个字符。
		func(s *types.Session) { s.Description = types.SkillMaintenanceSessionMarker },
		func(s *types.Session) { s.IMPlatform = "feishu" },
	} {
		invalid := input
		change(&invalid)
		deny(&invalid, uuid.NewString())
	}

	// 即使重放参数不符，归属或可见性变化仍应优先返回不存在，而非冲突。
	changed := input
	changed.Title = "different"
	for _, patch := range []map[string]any{
		{"tenant_id": 2}, {"user_id": "bob"}, {"user_id": ""}, {"user_id": nil},
		{"owner_auth_source": types.AuthSourceIM}, {"kind": types.SessionKindAgentDelegated},
		{"description": types.SkillMaintenanceSessionMarker}, {"description": types.EmbedSessionMarkerPrefix + "id"},
	} {
		key := uuid.NewString()
		first, _, err := repo.CreateOnce(ctx, &input, key)
		require.NoError(t, err)
		require.NoError(t, db.Model(first).UpdateColumns(patch).Error)
		deny(&changed, key)
	}
	key := uuid.NewString()
	first, _, err := repo.CreateOnce(ctx, &input, key)
	require.NoError(t, err)
	mapping := &testIMChannelSession{ID: uuid.NewString(), SessionID: first.ID, TenantID: 1, Platform: "feishu"}
	require.NoError(t, db.Create(mapping).Error)
	deny(&input, key)
	require.NoError(t, db.Delete(mapping).Error)
	deny(&changed, key)

	input.UserID = uuid.NewString()
	seedStatusUser(t, db, input.UserID, false, true)
	key = uuid.NewString()
	_, _, err = repo.CreateOnce(ctx, &input, key)
	require.NoError(t, err)
	require.NoError(t, db.Where("id = ?", input.UserID).Delete(&types.User{}).Error)
	deny(&input, key)
	deny(&input, uuid.NewString())
	var count int64
	require.NoError(t, db.Table("session_create_requests").Where("user_id = ?", input.UserID).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func testSessionCreateDelete(t *testing.T, db *gorm.DB) {
	ctx, repo := t.Context(), NewSessionRepository(db)
	input := types.Session{TenantID: 1, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb, Title: "private"}
	for _, hard := range []bool{false, true} {
		key := uuid.NewString()
		first, _, err := repo.CreateOnce(ctx, &input, key)
		require.NoError(t, err)
		// 另一个请求键不能绑定同一会话，即使属于其他租户。
		require.Error(t, db.Exec(`INSERT INTO session_create_requests
			(tenant_id, user_id, client_request_id, session_id, request_hash, created_at)
			SELECT 3, user_id, client_request_id, session_id, request_hash, created_at
			FROM session_create_requests WHERE session_id = ?`, first.ID).Error)
		if hard {
			require.NoError(t, db.Unscoped().Delete(first).Error)
		} else {
			rows, err := repo.DeleteCommittedSessions(ctx, 1, map[string][]string{"alice": {first.ID}})
			require.NoError(t, err)
			require.Len(t, rows, 1)
			// 即使原行日后被恢复，已经清理的请求键也不能重新绑定。
			require.NoError(t, db.Unscoped().Model(first).UpdateColumn("deleted_at", nil).Error)
		}
		var count int64
		require.NoError(t, db.Table("session_create_requests").
			Where("tenant_id = 1 AND user_id = 'alice' AND client_request_id = ?", key).
			Where("session_id IS NULL AND request_hash IS NULL AND created_at IS NULL").Count(&count).Error)
		require.EqualValues(t, 1, count)
		row, inserted, err := repo.CreateOnce(ctx, &input, key)
		require.ErrorIs(t, err, apperrors.ErrSessionNotFound)
		require.False(t, inserted)
		require.Nil(t, row)
	}
}

func testSessionCreateConcurrent(t *testing.T, db *gorm.DB) {
	ctx, repo, key := t.Context(), NewSessionRepository(db), uuid.NewString()
	input := types.Session{TenantID: 7, UserID: uuid.NewString(), OwnerAuthSource: types.AuthSourceWeb}
	seedStatusUser(t, db, input.UserID, false, true)
	const n = 12
	var rows [n]*types.Session
	var inserted [n]bool
	var errs [n]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			rows[i], inserted[i], errs[i] = repo.CreateOnce(ctx, &input, key)
		})
	}
	close(start)
	wg.Wait()
	var writes int
	for i := range n {
		require.NoError(t, errs[i])
		require.Equal(t, rows[0], rows[i])
		if inserted[i] {
			writes++
		}
	}
	require.Equal(t, 1, writes)
	var count int64
	require.NoError(t, db.Model(&types.Session{}).Where("user_id = ?", input.UserID).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestSessionCreateOnceMigratedSQLite(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", ".."))
	path := filepath.Join(t.TempDir(), "sessions.db")
	require.NoError(t, database.RunMigrationsWithOptions("sqlite3://unused", database.MigrationOptions{SQLiteDBPath: path}))
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000&_foreign_keys=on"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	var indexes int64
	require.NoError(t, db.Raw(`SELECT count(*) FROM pragma_index_list('session_create_requests')
		WHERE name = 'idx_session_create_requests_session_id' AND "unique" = 1 AND partial = 1`).Scan(&indexes).Error)
	require.EqualValues(t, 1, indexes)
	testSessionCreateConcurrent(t, db)
	testSessionCreateDelete(t, db)

	// 分别模拟会话插入被跳过、回执更新被跳过、两次写入成功但延迟约束在提交时失败。
	require.NoError(t, db.Exec(`CREATE TABLE refs (id TEXT REFERENCES sessions(id) DEFERRABLE INITIALLY DEFERRED)`).Error)
	ctx, repo := t.Context(), NewSessionRepository(db)
	input := types.Session{TenantID: 1, UserID: "rollback", OwnerAuthSource: types.AuthSourceWeb}
	key := uuid.NewString()
	for _, trigger := range []string{
		`BEFORE INSERT ON sessions BEGIN SELECT RAISE(IGNORE); END`,
		`BEFORE UPDATE ON session_create_requests BEGIN SELECT RAISE(IGNORE); END`,
		`AFTER UPDATE ON session_create_requests BEGIN INSERT INTO refs VALUES ('missing'); END`,
	} {
		require.NoError(t, db.Exec("CREATE TRIGGER fail_write "+trigger).Error)
		row, inserted, err := repo.CreateOnce(ctx, &input, key)
		require.Error(t, err)
		require.False(t, inserted)
		require.Nil(t, row)
		for _, table := range []string{"sessions", "session_create_requests"} {
			var count int64
			require.NoError(t, db.Table(table).Where("user_id = ?", input.UserID).Count(&count).Error)
			require.Zero(t, count)
		}
		require.NoError(t, db.Exec("DROP TRIGGER fail_write").Error)
	}
	_, inserted, err := repo.CreateOnce(ctx, &input, key)
	require.NoError(t, err)
	require.True(t, inserted)
}

func TestSessionCreateOncePostgresReplayLocks(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	require.NoError(t, err)
	input := types.Session{TenantID: 7, UserID: uuid.NewString(), OwnerAuthSource: types.AuthSourceWeb}
	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO session_create_requests .* ON CONFLICT .* DO NOTHING`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT .* FROM "users" .* FOR UPDATE`).WillReturnRows(
		sqlmock.NewRows([]string{"id", "deleted_at"}).AddRow(input.UserID, nil))
	mock.ExpectQuery(`SELECT .* FROM sessions AS s .* JOIN session_create_requests AS r .* FOR UPDATE OF "s"`).WillReturnRows(
		sqlmock.NewRows([]string{"session_id", "created_at", "request_hash"}))
	mock.ExpectRollback()
	row, inserted, err := NewSessionRepository(db).CreateOnce(t.Context(), &input, uuid.NewString())
	require.ErrorIs(t, err, apperrors.ErrSessionNotFound)
	require.False(t, inserted)
	require.Nil(t, row)
	require.NoError(t, mock.ExpectationsWereMet())
}
