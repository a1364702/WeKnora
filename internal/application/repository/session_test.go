package repository

import (
	"context"
	"fmt"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSessionRepositoryForTest(t *testing.T) (interfaces.SessionRepository, *gorm.DB) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Session{}))

	return NewSessionRepository(db), db
}

func createSessionForTest(t *testing.T, db *gorm.DB, tenantID uint64, userID string) *types.Session {
	t.Helper()

	session := &types.Session{
		TenantID: tenantID,
		UserID:   userID,
		Title:    userID + " session",
	}
	if userID == "" {
		session.Title = "legacy tenant session"
	}
	require.NoError(t, db.Create(session).Error)

	return session
}

func countActiveSessionsForTest(t *testing.T, db *gorm.DB, id string) int64 {
	t.Helper()

	var count int64
	require.NoError(t, db.Model(&types.Session{}).Where("id = ?", id).Count(&count).Error)
	return count
}

func sessionIDsForTest(sessions []*types.Session) []string {
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	return ids
}

func TestSessionRepositoryGetAndListHonorUserScope(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()
	aliceSession := createSessionForTest(t, db, 1, "alice")
	bobSession := createSessionForTest(t, db, 1, "bob")
	legacySession := createSessionForTest(t, db, 1, "")
	_ = createSessionForTest(t, db, 2, "bob")

	_, err := repo.Get(ctx, 1, "bob", aliceSession.ID)
	require.ErrorIs(t, err, apperrors.ErrSessionNotFound)

	got, err := repo.Get(ctx, 1, "bob", bobSession.ID)
	require.NoError(t, err)
	require.Equal(t, bobSession.ID, got.ID)

	got, err = repo.Get(ctx, 1, "bob", legacySession.ID)
	require.NoError(t, err)
	require.Equal(t, legacySession.ID, got.ID)

	sessions, err := repo.GetByTenantID(ctx, 1, "bob")
	require.NoError(t, err)
	require.ElementsMatch(t, []string{bobSession.ID, legacySession.ID}, sessionIDsForTest(sessions))

	var ids []string
	for page := 1; page <= 2; page++ {
		items, total, err := repo.QueryPaged(ctx, &types.SessionListQuery{
			TenantID: 1, UserID: "bob", Page: page, PageSize: 1,
		})
		require.NoError(t, err)
		require.EqualValues(t, 2, total)
		require.Len(t, items, 1)
		ids = append(ids, items[0].ID)
	}
	require.ElementsMatch(t, []string{bobSession.ID, legacySession.ID}, ids)
}

func TestSessionRepositoryUpdateHonorsUserScope(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := context.Background()
	aliceSession := createSessionForTest(t, db, 1, "alice")

	other := *aliceSession
	other.UserID = "bob"
	row, changed, err := repo.Update(ctx, &other, types.SessionUpdate{
		Title: &types.Change[string]{Old: aliceSession.Title, New: "bob update attempt"},
	})
	require.NoError(t, err)
	require.Nil(t, row)
	require.False(t, changed)

	var unchanged types.Session
	require.NoError(t, db.First(&unchanged, "id = ?", aliceSession.ID).Error)
	require.Equal(t, aliceSession.Title, unchanged.Title)

	row, changed, err = repo.Update(ctx, aliceSession, types.SessionUpdate{
		Title: &types.Change[string]{Old: aliceSession.Title, New: "alice updated session"},
	})
	require.NoError(t, err)
	require.NotNil(t, row)
	require.True(t, changed)

	var stored types.Session
	require.NoError(t, db.First(&stored, "id = ?", aliceSession.ID).Error)
	require.Equal(t, "alice updated session", stored.Title)
}

func TestSessionRepositoryUpdateChecksSubmittedFieldsAtWrite(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := t.Context()
	initial := createSessionForTest(t, db, 1, "alice")
	first, changed, err := repo.Update(ctx, initial, types.SessionUpdate{
		Description: &types.Change[string]{Old: "", New: "新描述"},
	})
	require.NoError(t, err)
	require.NotNil(t, first)
	require.True(t, changed)

	// 两次提交使用同一份读取结果，后一次改名保留已经落库的描述。
	title := &types.Change[string]{Old: initial.Title, New: "新标题"}
	second, changed, err := repo.Update(ctx, initial, types.SessionUpdate{Title: title})
	require.NoError(t, err)
	require.NotNil(t, second)
	require.True(t, second.TitleManual)
	require.Equal(t, "新描述", second.Description)
	require.True(t, changed)
	require.Equal(t, first.Version+1, second.Version)

	// 重复提交已达目标的字段不写入，也不递增版本。
	row, changed, err := repo.Update(ctx, second, types.SessionUpdate{Title: title})
	require.NoError(t, err)
	require.Same(t, second, row)
	require.False(t, changed)

	// 旧标题被另一端改过，整个请求都不能写入，即使描述仍然匹配。
	patch := types.SessionUpdate{
		Title:       &types.Change[string]{Old: initial.Title, New: "另一标题"},
		Description: &types.Change[string]{Old: "新描述", New: "另一描述"},
	}
	row, changed, err = repo.Update(ctx, first, patch)
	require.NoError(t, err)
	require.Nil(t, row)
	require.False(t, changed)

	stored, err := repo.Get(ctx, 1, "alice", initial.ID)
	require.NoError(t, err)
	row, changed, err = repo.Update(ctx, stored, patch)
	require.Equal(t, apperrors.FieldConflicts{"title": {Current: second.Title}}, err)
	require.Nil(t, row)
	require.False(t, changed)
	stored, err = repo.Get(ctx, 1, "alice", initial.ID)
	require.NoError(t, err)
	require.Equal(t, second.Version, stored.Version)
	require.Equal(t, second.Title, stored.Title)
	require.Equal(t, second.Description, stored.Description)
}

func TestSessionRepositoryDeleteHonorsUserScope(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := context.Background()
	aliceSession := createSessionForTest(t, db, 1, "alice")
	bobSession := createSessionForTest(t, db, 1, "bob")

	rows, err := repo.DeleteCommittedSessions(ctx, 1, map[string][]string{"bob": {aliceSession.ID}})
	require.NoError(t, err)
	require.Empty(t, rows)
	require.EqualValues(t, 1, countActiveSessionsForTest(t, db, aliceSession.ID))

	rows, err = repo.DeleteCommittedSessions(ctx, 1, map[string][]string{"bob": {bobSession.ID}})
	require.NoError(t, err)
	require.Equal(t, []string{bobSession.ID}, sessionIDsForTest(rows))
	require.Zero(t, countActiveSessionsForTest(t, db, bobSession.ID))
}

func TestSessionRepositoryBatchDeleteHonorsUserScope(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := context.Background()
	aliceSession := createSessionForTest(t, db, 1, "alice")
	bobSession := createSessionForTest(t, db, 1, "bob")
	legacySession := createSessionForTest(t, db, 1, "")

	rows, err := repo.DeleteCommittedSessions(ctx, 1, map[string][]string{
		"bob": {aliceSession.ID, bobSession.ID},
		"":    {legacySession.ID},
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{bobSession.ID, legacySession.ID}, sessionIDsForTest(rows))
	require.EqualValues(t, 1, countActiveSessionsForTest(t, db, aliceSession.ID))
	require.Zero(t, countActiveSessionsForTest(t, db, bobSession.ID))
	require.Zero(t, countActiveSessionsForTest(t, db, legacySession.ID))
}

func TestSessionRepositoryDeleteAllHonorsUserScope(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := context.Background()
	aliceSession := createSessionForTest(t, db, 1, "alice")
	bobSession := createSessionForTest(t, db, 1, "bob")
	legacySession := createSessionForTest(t, db, 1, "")
	otherTenantSession := createSessionForTest(t, db, 2, "bob")

	listed, err := repo.GetByTenantID(ctx, 1, "bob")
	require.NoError(t, err)
	idsByOwner := make(map[string][]string)
	for _, session := range listed {
		idsByOwner[session.UserID] = append(idsByOwner[session.UserID], session.ID)
	}
	// 清空只删除列出时的可见会话，不能波及之后新建的会话。
	newSession := createSessionForTest(t, db, 1, "bob")
	rows, err := repo.DeleteCommittedSessions(ctx, 1, idsByOwner)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{bobSession.ID, legacySession.ID}, sessionIDsForTest(rows))
	require.EqualValues(t, 1, countActiveSessionsForTest(t, db, newSession.ID))
	require.EqualValues(t, 1, countActiveSessionsForTest(t, db, aliceSession.ID))
	require.Zero(t, countActiveSessionsForTest(t, db, bobSession.ID))
	require.Zero(t, countActiveSessionsForTest(t, db, legacySession.ID))
	require.EqualValues(t, 1, countActiveSessionsForTest(t, db, otherTenantSession.ID))
}

// im_channel_sessions row for QueryPaged source-filter tests. Mirrors the columns
// the LEFT JOIN projects; kept local to avoid importing internal/im.
type testIMChannelSession struct {
	ID          string `gorm:"primaryKey"`
	SessionID   string
	Platform    string
	ChatID      string
	ThreadID    string
	UserID      string
	AgentID     string
	IMChannelID string `gorm:"column:im_channel_id"`
	TenantID    uint64
	DeletedAt   gorm.DeletedAt
}

func (testIMChannelSession) TableName() string { return "im_channel_sessions" }

func listItemIDsForTest(items []*types.SessionListItem) []string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	return ids
}

// A /clear (or session recycling) soft-deletes the IM mapping and starts a fresh
// session. The old session must stay under its IM platform, not leak into "web"
// (which would happen if the source-filter join excluded soft-deleted mappings).
func TestSessionRepositoryQueryPagedKeepsClearedIMSessionsOutOfWeb(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	web := createSessionForTest(t, db, 1, "alice")     // never bound to IM -> web
	active := createSessionForTest(t, db, 1, "alice")  // active IM mapping
	cleared := createSessionForTest(t, db, 1, "alice") // IM mapping soft-deleted by /clear

	require.NoError(t, db.Create(&testIMChannelSession{
		ID: "m-active", SessionID: active.ID, Platform: "wecom", TenantID: 1,
	}).Error)
	clearedMapping := &testIMChannelSession{
		ID: "m-cleared", SessionID: cleared.ID, Platform: "wecom", TenantID: 1,
	}
	require.NoError(t, db.Create(clearedMapping).Error)
	require.NoError(t, db.Delete(clearedMapping).Error) // soft-delete, as /clear does

	webItems, _, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "alice", Source: "web", Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.Equal(t, []string{web.ID}, listItemIDsForTest(webItems),
		"web must exclude sessions that ever had an IM mapping, including cleared ones")

	wecomItems, _, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "alice", Source: "wecom", Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{active.ID, cleared.ID}, listItemIDsForTest(wecomItems),
		"wecom must include both the active and the cleared IM session")
}

func TestSessionRepositoryQueryPagedSplitsWebAndEmbedSessions(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	web := createSessionForTest(t, db, 1, "alice")
	embed := createSessionForTest(t, db, 1, "alice")
	require.NoError(t, db.Model(&types.Session{}).Where("id = ?", embed.ID).
		Update("description", types.EmbedSessionMarkerPrefix+"ch-1").Error)

	webItems, _, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "alice", Source: "web", Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.Equal(t, []string{web.ID}, listItemIDsForTest(webItems))

	embedItems, _, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "alice", Source: "embed:ch-1", Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.Equal(t, []string{embed.ID}, listItemIDsForTest(embedItems))
}

// The "web" source is user chats only; API-key sessions live in the
// admin-only "api" bucket and must never leak into a tenant-wide web listing.
// Legacy tenant-level rows (user_id "") must still show up in web.
func TestSessionRepositoryQueryPagedWebExcludesAPIKeySessions(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	legacy := createSessionForTest(t, db, 1, "") // legacy tenant web row
	_ = createSessionForTest(t, db, 1, types.SessionOwnerAPITenantKeyPrefix+"1:10")
	_ = createSessionForTest(t, db, 1, types.SessionOwnerAPIExternalUserPrefix+"1:alice")

	items, _, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "", Source: "web", Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.Equal(t, []string{legacy.ID}, listItemIDsForTest(items),
		"web must keep legacy tenant rows but exclude API-key sessions")
}

func TestSessionRepositoryGetIMPlatform(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	imSession := createSessionForTest(t, db, 1, "alice")
	require.NoError(t, db.Create(&testIMChannelSession{
		ID: "ics-1", SessionID: imSession.ID, Platform: "feishu",
	}).Error)
	webSession := createSessionForTest(t, db, 1, "alice")

	platform, err := repo.GetIMPlatform(ctx, 1, imSession.ID)
	require.NoError(t, err)
	require.Equal(t, "feishu", platform)

	platform, err = repo.GetIMPlatform(ctx, 1, webSession.ID)
	require.NoError(t, err)
	require.Equal(t, "", platform)

	// Cross-tenant lookup must not leak the mapping.
	platform, err = repo.GetIMPlatform(ctx, 2, imSession.ID)
	require.NoError(t, err)
	require.Equal(t, "", platform)
}

func TestSessionRepositoryGetIMSessionIDs(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	ctx := t.Context()
	// 空输入不访问映射表；查询失败不能当成没有 IM 会话。
	mapped, err := repo.GetIMSessionIDs(ctx, 1, nil)
	require.NoError(t, err)
	require.Empty(t, mapped)
	mapped, err = repo.GetIMSessionIDs(ctx, 1, []string{"missing"})
	require.Error(t, err)
	require.Nil(t, mapped)

	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	active := createSessionForTest(t, db, 1, "alice")
	cleared := createSessionForTest(t, db, 1, "alice")
	web := createSessionForTest(t, db, 1, "alice")
	other := createSessionForTest(t, db, 2, "alice")
	unrequested := createSessionForTest(t, db, 1, "alice")
	for _, session := range []*types.Session{active, cleared, other, unrequested} {
		require.NoError(t, db.Create(&testIMChannelSession{
			ID: session.ID, SessionID: session.ID, TenantID: session.TenantID, Platform: "wecom",
		}).Error)
	}
	require.NoError(t, db.Delete(&testIMChannelSession{}, "session_id = ?", cleared.ID).Error)
	deleted, err := repo.DeleteCommittedSessions(ctx, 1, map[string][]string{"alice": {cleared.ID, web.ID}})
	require.NoError(t, err)
	require.Len(t, deleted, 2)

	// 新版 SQLite 允许更多参数，显式检查每次查询仍兼容 999 个参数的上限。
	queries := 0
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:im_batches", func(tx *gorm.DB) {
		queries++
		require.LessOrEqual(t, len(tx.Statement.Vars), 999)
	}))
	ids := []string{active.ID, active.ID, web.ID, other.ID}
	for i := range 1000 {
		ids = append(ids, fmt.Sprintf("missing-%d", i))
	}
	mapped, err = repo.GetIMSessionIDs(ctx, 1, append(ids, cleared.ID))
	require.NoError(t, err)
	require.Equal(t, map[string]bool{active.ID: true, cleared.ID: true}, mapped)
	require.Equal(t, 2, queries)
}

func TestSessionRepositoryQueryPagedAPISourceReturnsAllTenantAPIKeySessions(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	// API requests without and with external-user identity, plus a web user and
	// cross-tenant API sessions.
	key1 := createSessionForTest(t, db, 1, types.SessionOwnerAPITenantKeyPrefix+"1:10")
	key2 := createSessionForTest(t, db, 1, types.SessionOwnerAPITenantKeyPrefix+"1:20")
	directHeader := createSessionForTest(t, db, 1, types.SessionOwnerAPIExternalUserPrefix+"1:alice")
	signedToken := createSessionForTest(t, db, 1, types.SessionOwnerAPIExternalUserPrefix+"1:bob")
	_ = createSessionForTest(t, db, 1, "alice")
	_ = createSessionForTest(t, db, 2, types.SessionOwnerAPITenantKeyPrefix+"2:30")
	_ = createSessionForTest(t, db, 2, types.SessionOwnerAPIExternalUserPrefix+"2:mallory")

	// The admin view clears UserID, so every API-key session in the tenant is
	// returned regardless of which key created it.
	items, total, err := repo.QueryPaged(ctx, &types.SessionListQuery{
		TenantID: 1, UserID: "", Source: types.SessionSourceAPI, Page: 1, PageSize: 50,
	})
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.ElementsMatch(
		t,
		[]string{key1.ID, key2.ID, directHeader.ID, signedToken.ID},
		listItemIDsForTest(items),
	)
}

// Maintenance sessions (skill install / remove) are real sessions with real
// transcripts, but they are infrastructure, not conversations. They must be
// invisible in every bucket — including the unfiltered listing, which is why
// the exclusion lives in applyBase and not in the "web" source branch.
func TestSessionRepositoryQueryPagedHidesMaintenanceSessions(t *testing.T) {
	repo, db := newSessionRepositoryForTest(t)
	require.NoError(t, db.AutoMigrate(&testIMChannelSession{}))
	ctx := context.Background()

	web := createSessionForTest(t, db, 1, "alice")
	maintenance := createSessionForTest(t, db, 1, "alice")
	require.NoError(t, db.Model(&types.Session{}).Where("id = ?", maintenance.ID).
		Update("description", types.SkillMaintenanceSessionMarker+"install").Error)

	for _, source := range []string{"", "web"} {
		items, total, err := repo.QueryPaged(ctx, &types.SessionListQuery{
			TenantID: 1, UserID: "alice", Source: source, Page: 1, PageSize: 50,
		})
		require.NoError(t, err)
		require.Equal(t, []string{web.ID}, listItemIDsForTest(items),
			"source=%q must not list the maintenance session", source)
		require.EqualValues(t, 1, total,
			"source=%q count must not include the maintenance session", source)
	}
}
