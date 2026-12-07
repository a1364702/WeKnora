package service

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newSkillPackageTestService(t *testing.T) (*TenantSkillService, *gorm.DB, *installFixture) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "packages.db")+"?_foreign_keys=on"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}))
	for _, name := range []string{
		"000022_mcp_endpoints.up.sql",
		"000028_tenant_skills_and_env_vars.up.sql",
		"000063_workspace_skill_packages.up.sql",
		"000064_skill_package_files.up.sql",
	} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "sqlite", name))
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(migration)).Error, name)
	}
	storage := &installFixture{t: t}
	svc := NewTenantSkillService(repository.NewTenantSkillRepository(db), nil, &installStorageResolver{fx: storage},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, HostSandboxManager{}, repository.NewSkillPackageRepository(db))
	return svc, db, storage
}

func TestSaveSkillPackagePersistsKnowledgeBaseAndRevisionTogether(t *testing.T) {
	svc, db, storage := newSkillPackageTestService(t)
	ctx := t.Context()
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "owned", TenantID: 7, Name: "Owned"}).Error)
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "second", TenantID: 7, Name: "Second"}).Error)
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "foreign", TenantID: 8, Name: "Foreign"}).Error)
	archive := zipBundle(t, map[string]string{"SKILL.md": validSkillMD, "notes.md": "first"})
	_, err := svc.SaveSkillPackage(ctx, 7, archive, "", "foreign")
	require.ErrorContains(t, err, "not found")
	require.Len(t, storage.storedBundles, 3)
	require.Len(t, storage.deletedBundles, 3)
	for ref := range storage.storedBundles {
		require.Contains(t, storage.deletedBundles, ref)
	}
	packages, err := svc.ListSkillPackages(ctx, 7, SkillPackageQuery{})
	require.NoError(t, err)
	require.Empty(t, packages)

	const failFileWrite = `CREATE TRIGGER reject_package_files BEFORE INSERT ON skill_package_files
		BEGIN SELECT RAISE(ABORT, 'file directory write failed'); END`
	require.NoError(t, db.Exec(failFileWrite).Error)
	_, err = svc.SaveSkillPackage(ctx, 7, archive, "", "owned")
	require.ErrorContains(t, err, "file directory write failed")
	for _, table := range []string{"tenant_skill_catalog", "knowledge_base_skill_packages", "skill_package_files"} {
		var count int64
		require.NoError(t, db.Table(table).Count(&count).Error)
		require.Zero(t, count, table)
	}
	require.NoError(t, db.Exec("DROP TRIGGER reject_package_files").Error)
	pkg, err := svc.SaveSkillPackage(ctx, 7, archive, "", "owned")
	require.NoError(t, err)
	require.EqualValues(t, 1, pkg.Revision)
	linked, err := svc.ListSkillPackages(ctx, 7, SkillPackageQuery{KnowledgeBaseID: "owned"})
	require.NoError(t, err)
	require.Len(t, linked, 1)
	require.Equal(t, pkg.ID, linked[0].ID)
	require.Len(t, linked[0].References, 1)
	require.Equal(t, "owned", linked[0].References[0].KnowledgeBaseID)
	require.Equal(t, "direct", linked[0].References[0].Source)
	file, err := svc.ReadSkillPackageFile(ctx, 7, pkg.ID, "notes.md")
	require.NoError(t, err)
	require.Equal(t, "first", file.Content)

	replacement := zipBundle(t, map[string]string{"SKILL.md": validSkillMD, "notes.md": "replacement"})
	_, err = svc.SaveSkillPackage(ctx, 7, replacement, pkg.ID, "foreign")
	require.ErrorContains(t, err, "not found")
	require.NoError(t, db.Exec(failFileWrite).Error)
	_, err = svc.SaveSkillPackage(ctx, 7, replacement, pkg.ID, "second")
	require.ErrorContains(t, err, "file directory write failed")
	second, err := svc.ListSkillPackages(ctx, 7, SkillPackageQuery{KnowledgeBaseID: "second"})
	require.NoError(t, err)
	require.Empty(t, second)
	linked, err = svc.ListSkillPackages(ctx, 7, SkillPackageQuery{KnowledgeBaseID: "owned"})
	require.NoError(t, err)
	require.Len(t, linked, 1)
	require.Equal(t, pkg.Revision, linked[0].Revision)
	_, downloaded, err := svc.DownloadSkillPackage(ctx, 7, pkg.ID)
	require.NoError(t, err)
	require.Equal(t, archive, downloaded)
	file, err = svc.ReadSkillPackageFile(ctx, 7, pkg.ID, "notes.md")
	require.NoError(t, err)
	require.Equal(t, "first", file.Content)
}

func TestSkillPackageFileRevision(t *testing.T) {
	svc, _, _ := newSkillPackageTestService(t)
	ctx := t.Context()
	first, err := svc.CreateSkillPackage(ctx, 7, map[string]string{
		"SKILL.md": validSkillMD, "references/keep.txt": "keep", "obsolete.txt": "remove",
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, first.Revision)
	next, err := svc.UpdateSkillPackage(ctx, 7, first.ID, types.SkillPackageUpdate{
		Revision: first.Revision, Files: map[string]string{"scripts/example.sh": "echo hello"}, DeleteFiles: []string{"obsolete.txt"},
	})
	require.NoError(t, err)
	require.EqualValues(t, 2, next.Revision)
	require.Equal(t, first.ID, next.ID)
	oldEntries, err := svc.packageStore.ListSkillPackageRevisionFiles(ctx, 7, first.ID, first.Revision)
	require.NoError(t, err)
	newEntries, err := svc.packageStore.ListSkillPackageRevisionFiles(ctx, 7, first.ID, next.Revision)
	require.NoError(t, err)
	require.Len(t, oldEntries, 3)
	require.Len(t, newEntries, 3)
	require.Equal(t, "references/keep.txt", oldEntries[2].Path)
	require.Equal(t, "references/keep.txt", newEntries[1].Path)
	require.Equal(t, oldEntries[2].StorageRef, newEntries[1].StorageRef)
	_, err = svc.UpdateSkillPackage(ctx, 7, first.ID, types.SkillPackageUpdate{Revision: first.Revision, Files: map[string]string{"lost.txt": "no"}})
	require.ErrorContains(t, err, "revision changed")
	_, err = svc.UpdateSkillPackage(ctx, 7, first.ID, types.SkillPackageUpdate{Revision: next.Revision, DeleteFiles: []string{"SKILL.md"}})
	require.ErrorContains(t, err, "SKILL.md is required")
	_, err = svc.ReadSkillPackageFile(ctx, 7, first.ID, "obsolete.txt")
	require.ErrorContains(t, err, "file not found")
	_, archive, err := svc.DownloadSkillPackage(ctx, 7, first.ID)
	require.NoError(t, err)
	parsed, err := ParseSkillBundle(archive)
	require.NoError(t, err)
	require.Equal(t, "echo hello", string(parsed.Files["scripts/example.sh"]))
	require.NotContains(t, parsed.Files, "obsolete.txt")
}

func TestSkillPackageEditsLegacyArchive(t *testing.T) {
	svc, _, _ := newSkillPackageTestService(t)
	ctx := t.Context()
	legacy, err := svc.RegisterCatalogFromArchive(ctx, 7, zipBundle(t, map[string]string{
		"SKILL.md": validSkillMD, "asset.bin": "\x00\xff",
	}))
	require.NoError(t, err)
	require.Zero(t, legacy.Revision)
	next, err := svc.UpdateSkillPackage(ctx, 7, legacy.ID, types.SkillPackageUpdate{
		Revision: legacy.Revision, Files: map[string]string{"notes.md": "# Notes"},
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, next.Revision)
	file, err := svc.ReadSkillPackageFile(ctx, 7, legacy.ID, "asset.bin")
	require.NoError(t, err)
	require.True(t, file.Binary)
}

func TestSkillPackageRoundTrip(t *testing.T) {
	svc, _, storage := newSkillPackageTestService(t)
	ctx := t.Context()
	archive := zipBundle(t, map[string]string{
		"SKILL.md": validSkillMD, "references/example.md": "# Example",
		"scripts/sample.sh": "echo preview", "templates/sample.bin": "\x00\xff",
	})
	preview, err := svc.InspectSkillPackage(ctx, 7, archive)
	require.NoError(t, err)
	require.Equal(t, 4, preview.FileCount)
	require.Nil(t, preview.Existing)
	require.Zero(t, storage.savedBundles)

	pkg, err := svc.SaveSkillPackage(ctx, 7, archive, "", "")
	require.NoError(t, err)
	rows, err := svc.ListSkillPackages(ctx, 7, SkillPackageQuery{Name: "Extract Text"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, pkg.ID, rows[0].ID)
	rows, err = svc.ListSkillPackages(ctx, 7, SkillPackageQuery{AllowedKnowledgeBaseIDs: []string{}})
	require.NoError(t, err)
	require.Empty(t, rows)
	preview, err = svc.InspectSkillPackage(ctx, 7, archive)
	require.NoError(t, err)
	require.Equal(t, pkg.ID, preview.Existing.ID)
	_, err = svc.SaveSkillPackage(ctx, 7, archive, "", "")
	require.ErrorContains(t, err, "already exists")
	_, downloaded, err := svc.DownloadSkillPackage(ctx, 7, pkg.ID)
	require.NoError(t, err)
	require.Equal(t, archive, downloaded)
	_, _, err = svc.DownloadSkillPackage(ctx, 8, pkg.ID)
	require.ErrorContains(t, err, "not accessible")
	files, err := svc.ListSkillPackageFiles(ctx, 7, pkg.ID)
	require.NoError(t, err)
	require.Len(t, files, 4)
	file, err := svc.ReadSkillPackageFile(ctx, 7, pkg.ID, "scripts/sample.sh")
	require.NoError(t, err)
	require.Equal(t, "echo preview", file.Content)
	file, err = svc.ReadSkillPackageFile(ctx, 7, pkg.ID, "templates/sample.bin")
	require.NoError(t, err)
	require.True(t, file.Binary)
	require.Empty(t, file.Content)
	installs, err := svc.skills.ListSkillsByTenant(ctx, 7)
	require.NoError(t, err)
	require.Empty(t, installs)

	_, err = svc.SaveSkillPackage(ctx, 7, []byte("not a ZIP"), pkg.ID, "")
	require.ErrorIs(t, err, ErrSkillBundleInvalid)
	_, downloaded, err = svc.DownloadSkillPackage(ctx, 7, pkg.ID)
	require.NoError(t, err)
	require.Equal(t, archive, downloaded)
	replacement := zipBundle(t, map[string]string{
		"SKILL.md": "---\nname: renamed\ndescription: Updated package\nversion: '2'\n---\nInstructions",
	})
	updated, err := svc.SaveSkillPackage(ctx, 7, replacement, pkg.ID, "")
	require.NoError(t, err)
	require.Equal(t, pkg.ID, updated.ID)
	require.Equal(t, "renamed", updated.Name)
	name, downloaded, err := svc.DownloadSkillPackage(ctx, 7, pkg.ID)
	require.NoError(t, err)
	require.Equal(t, "renamed", name)
	require.Equal(t, replacement, downloaded)
}

func TestSkillPackageRejectsUnsafeZIPPaths(t *testing.T) {
	for _, name := range []string{"../outside/", "assets/../../escape.txt", "C:/outside", `..\outside`, "link"} {
		t.Run(name, func(t *testing.T) {
			var archive bytes.Buffer
			w := zip.NewWriter(&archive)
			manifest, err := w.Create("SKILL.md")
			require.NoError(t, err)
			_, err = manifest.Write([]byte(validSkillMD))
			require.NoError(t, err)
			h := &zip.FileHeader{Name: name}
			if name == "link" {
				h.SetMode(os.ModeSymlink | 0o777)
			}
			_, err = w.CreateHeader(h)
			require.NoError(t, err)
			require.NoError(t, w.Close())
			_, err = ParseSkillBundle(archive.Bytes())
			require.ErrorIs(t, err, ErrSkillBundleInvalid)
		})
	}
}
