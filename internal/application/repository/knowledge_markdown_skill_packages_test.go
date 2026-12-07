package repository

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMarkdownSkillPackageIDs(t *testing.T) {
	inline, reference, table := uuid.NewString(), uuid.NewString(), uuid.NewString()
	path := "/skill-packages/" + uuid.NewString()
	markdown := strings.Join([]string{
		"[inline](/skill-packages/" + inline + ` "title")`,
		"[duplicate](</skill-packages/" + strings.ToUpper(inline) + ">)",
		"[reference][package]",
		"",
		"[package]: /skill-packages/" + reference,
		"",
		"| Package |",
		"| --- |",
		"| [table](/skill-packages/" + table + ") |",
		"",
		"![image](" + path + ")",
		"`[inline code](" + path + ")`",
		"<a href=\"" + path + "\">HTML</a>",
		"<" + path + ">",
		path,
		"[absolute](https://example.test" + path + ")",
		"[network-path](//example.test" + path + ")",
		"[relative](" + path[1:] + ")",
		"[query](" + path + "?x=1)",
		"[fragment](" + path + "#top)",
		"[trailing slash](" + path + "/)",
		"[subpath](" + path + "/file)",
		"[encoded](" + strings.Replace(path, "-", "%2D", 1) + ")",
		"[bad UUID](/skill-packages/zzzzzzzz-aaaa-bbbb-cccc-dddddddddddd)",
		"",
		"    [indented code](" + path + ")",
		"",
		"```md",
		"[fenced code](" + path + ")",
		"```",
	}, "\n")
	require.Equal(t, []string{inline, reference, table}, markdownSkillPackageIDs(markdown))
}

func migrateSkillPackageTestDB(t *testing.T, db *gorm.DB, migration string) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.TenantSkillCatalogEntity{}))
	up, err := os.ReadFile(migration + ".up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	t.Cleanup(func() {
		down, err := os.ReadFile(migration + ".down.sql")
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(down)).Error)
		require.False(t, db.Migrator().HasTable("document_skill_packages"))
		require.False(t, db.Migrator().HasTable("knowledge_base_skill_packages"))
	})
}

func TestWorkspaceSkillPackageSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.ToSlash(filepath.Join(t.TempDir(), "packages.db"))+"?_foreign_keys=on"), &gorm.Config{})
	require.NoError(t, err)
	migrateSkillPackageTestDB(t, db, "../../../migrations/sqlite/000063_workspace_skill_packages")
	t.Run("save", func(t *testing.T) { testMarkdownSkillPackageSave(t, db) })
	t.Run("cleanup", func(t *testing.T) { testWorkspaceSkillPackageCleanup(t, db) })
}

func TestWorkspaceSkillPackagePostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run PostgreSQL repository tests")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, adminSQL.Close()) })
	schema := "skill_package_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	if strings.Contains(dsn, "://") {
		u, err := url.Parse(dsn)
		require.NoError(t, err)
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	migrateSkillPackageTestDB(t, db, "../../../migrations/versioned/000148_workspace_skill_packages")
	t.Run("save", func(t *testing.T) { testMarkdownSkillPackageSave(t, db) })
	t.Run("cleanup", func(t *testing.T) { testWorkspaceSkillPackageCleanup(t, db) })
}

func testMarkdownSkillPackageSave(t *testing.T, db *gorm.DB) {
	repo := NewKnowledgeRepository(db)
	ownerCtx := types.WithCaller(types.WithExecutionTenant(t.Context(), 7), types.Caller{TenantID: 7})
	sharedCtx := types.WithExecutionTenant(types.WithCaller(t.Context(), types.Caller{TenantID: 8}), 7)
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "kb", TenantID: 7}).Error)
	first, second, cross, deleted, missing := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	require.NoError(t, db.Create(&[]types.TenantSkillCatalogEntity{
		{ID: first, TenantID: 7}, {ID: second, TenantID: 7}, {ID: cross, TenantID: 8}, {ID: deleted, TenantID: 7},
	}).Error)
	require.NoError(t, db.Where("id = ?", deleted).Delete(&types.TenantSkillCatalogEntity{}).Error)

	doc := &types.Knowledge{TenantID: 7, KnowledgeBaseID: "kb", Type: types.KnowledgeTypeManual}
	links := func(ids ...string) string {
		var body strings.Builder
		for _, id := range ids {
			fmt.Fprintf(&body, "[package](/skill-packages/%s)\n", id)
		}
		return body.String()
	}
	setBody := func(body string) {
		require.NoError(t, doc.SetManualMetadata(types.NewManualKnowledgeMetadata(body, types.ManualKnowledgeStatusDraft, 1)))
	}
	check := func(want ...string) {
		t.Helper()
		var rows []struct{ SkillPackageID, Source string }
		require.NoError(t, db.Table("document_skill_packages").Where("document_id = ?", doc.ID).Find(&rows).Error)
		var got []string
		for _, row := range rows {
			got = append(got, row.SkillPackageID+":"+row.Source)
		}
		require.ElementsMatch(t, want, got)
	}

	body := links(first, first, cross, deleted, missing)
	setBody(body)
	plain := *doc
	require.NoError(t, repo.CreateKnowledge(ownerCtx, &plain))
	var count int64
	require.NoError(t, db.Table("document_skill_packages").Where("document_id = ?", plain.ID).Count(&count).Error)
	require.Zero(t, count)

	require.NoError(t, repo.CreateManualKnowledge(ownerCtx, doc))
	check(first + ":markdown")
	require.NoError(t, db.Exec("INSERT INTO document_skill_packages VALUES (?, ?, 'manual')", doc.ID, first).Error)

	body = links(first, second, cross)
	setBody(body)
	require.NoError(t, repo.UpdateManualKnowledge(sharedCtx, doc))
	check(first+":markdown", first+":manual")

	body = "No links"
	setBody(body)
	require.NoError(t, repo.UpdateManualKnowledge(sharedCtx, doc))
	check(first + ":manual")

	body = links(second)
	setBody(body)
	require.NoError(t, repo.UpdateManualKnowledge(ownerCtx, doc))
	doc.Description = "Metadata only"
	require.NoError(t, repo.UpdateKnowledge(ownerCtx, doc))
	check(first+":manual", second+":markdown")

	// Fail the link insert after the document write and stale-link removal.
	if db.Dialector.Name() == "postgres" {
		require.NoError(t, db.Exec(`CREATE FUNCTION reject_markdown_link() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN RAISE EXCEPTION 'reject markdown link'; END; $$;
			CREATE TRIGGER reject_markdown_link BEFORE INSERT ON document_skill_packages
			FOR EACH ROW EXECUTE FUNCTION reject_markdown_link()`).Error)
	} else {
		require.NoError(t, db.Exec(`CREATE TRIGGER reject_markdown_link BEFORE INSERT ON document_skill_packages
			BEGIN SELECT RAISE(ABORT, 'reject markdown link'); END`).Error)
	}
	before := body
	body = links(first)
	setBody(body)
	require.ErrorContains(t, repo.UpdateManualKnowledge(ownerCtx, doc), "reject markdown link")
	stored, err := repo.GetKnowledgeByID(ownerCtx, 7, doc.ID)
	require.NoError(t, err)
	meta, err := stored.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, before, meta.Content)
	check(first+":manual", second+":markdown")

	failed := &types.Knowledge{TenantID: 7, KnowledgeBaseID: "kb", Type: types.KnowledgeTypeManual}
	require.NoError(t, failed.SetManualMetadata(types.NewManualKnowledgeMetadata(body, types.ManualKnowledgeStatusDraft, 1)))
	require.ErrorContains(t, repo.CreateManualKnowledge(ownerCtx, failed), "reject markdown link")
	_, err = repo.GetKnowledgeByID(ownerCtx, 7, failed.ID)
	require.ErrorIs(t, err, ErrKnowledgeNotFound)
	if db.Dialector.Name() == "postgres" {
		require.NoError(t, db.Exec("DROP TRIGGER reject_markdown_link ON document_skill_packages; DROP FUNCTION reject_markdown_link()").Error)
	} else {
		require.NoError(t, db.Exec("DROP TRIGGER reject_markdown_link").Error)
	}

	foreignKB := &types.KnowledgeBase{ID: "foreign-kb", TenantID: 8}
	require.NoError(t, db.Create(foreignKB).Error)
	foreign := *doc
	foreign.TenantID, foreign.KnowledgeBaseID = foreignKB.TenantID, foreignKB.ID
	require.ErrorIs(t, repo.UpdateManualKnowledge(sharedCtx, &foreign), ErrKnowledgeNotFound)
	check(first+":manual", second+":markdown")

	require.NoError(t, repo.DeleteKnowledge(ownerCtx, 7, doc.ID))
	require.ErrorIs(t, repo.UpdateManualKnowledge(ownerCtx, doc), ErrKnowledgeNotFound)
	_, err = repo.GetKnowledgeByID(ownerCtx, 7, doc.ID)
	require.ErrorIs(t, err, ErrKnowledgeNotFound)
	check()
}

func testWorkspaceSkillPackageCleanup(t *testing.T, db *gorm.DB) {
	for _, op := range []struct {
		query  string
		kbRows int
	}{
		{"UPDATE knowledge_bases SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", 0},
		{"DELETE FROM knowledge_bases WHERE id = ?", 0},
		{"UPDATE knowledges SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", 1},
		{"DELETE FROM knowledges WHERE id = ?", 1},
		{"UPDATE tenant_skill_catalog SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", 0},
		{"DELETE FROM tenant_skill_catalog WHERE id = ?", 0},
	} {
		t.Run(op.query, func(t *testing.T) {
			id := uuid.NewString()
			require.NoError(t, db.Create(&types.KnowledgeBase{ID: id, TenantID: 7}).Error)
			require.NoError(t, db.Create(&types.Knowledge{ID: id, KnowledgeBaseID: id, TenantID: 7}).Error)
			require.NoError(t, db.Create(&types.TenantSkillCatalogEntity{ID: id, TenantID: 7}).Error)
			require.NoError(t, db.Exec("INSERT INTO knowledge_base_skill_packages VALUES (?, ?)", id, id).Error)
			require.Error(t, db.Exec("INSERT INTO document_skill_packages VALUES (?, ?, 'unknown')", id, id).Error)
			require.NoError(t, db.Exec("INSERT INTO document_skill_packages VALUES (?, ?, 'manual'), (?, ?, 'markdown')", id, id, id, id).Error)
			require.NoError(t, db.Exec(op.query, id).Error)
			var kbRows, docRows int
			require.NoError(t, db.Raw("SELECT COUNT(*) FROM knowledge_base_skill_packages WHERE skill_package_id = ?", id).Scan(&kbRows).Error)
			require.NoError(t, db.Raw("SELECT COUNT(*) FROM document_skill_packages WHERE skill_package_id = ?", id).Scan(&docRows).Error)
			require.Equal(t, op.kbRows, kbRows)
			require.Zero(t, docRows)
		})
	}
}
