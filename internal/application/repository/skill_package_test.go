package repository

import (
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSkillPackageReferencesByPackageAndResource(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(filepath.ToSlash(filepath.Join(t.TempDir(), "refs.db"))+"?_foreign_keys=on"), &gorm.Config{})
	require.NoError(t, err)
	migrateSkillPackageTestDB(t, db, "../../../migrations/sqlite/000063_workspace_skill_packages")
	r := NewSkillPackageRepository(db)
	catalog := NewTenantSkillRepository(db)
	require.NoError(t, db.Create(&[]types.KnowledgeBase{
		{ID: "kb-1", Name: "First", TenantID: 7}, {ID: "kb-2", Name: "Second", TenantID: 7}, {ID: "foreign", TenantID: 8},
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb-2", Title: "Reference"}).Error)
	pkg := &types.TenantSkillCatalogEntity{ID: "package", Name: "Example", TenantID: 7}
	require.NoError(t, r.SaveCatalogWithKnowledgeBase(ctx, pkg, "kb-1", true))
	foreign, err := catalog.GetCatalog(ctx, 8, pkg.ID)
	require.NoError(t, err)
	require.Nil(t, foreign)
	require.NoError(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-2", "", true))
	require.NoError(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-2", "doc", true))
	require.NoError(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-2", "doc", true))
	require.NoError(t, db.Exec("INSERT INTO document_skill_packages VALUES (?, ?, 'markdown')", "doc", pkg.ID).Error)
	require.ErrorIs(t, r.SetSkillPackageReference(ctx, 8, pkg.ID, "foreign", "", true), gorm.ErrRecordNotFound)
	require.ErrorIs(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-1", "doc", true), gorm.ErrRecordNotFound)

	refs, err := r.ListSkillPackageReferences(ctx, 7, pkg.ID, "", "", nil)
	require.NoError(t, err)
	require.Len(t, refs, 4)
	require.Equal(t, "First", refs[0].KnowledgeBaseName)
	refs, err = r.ListSkillPackageReferences(ctx, 7, pkg.ID, "", "", []string{"kb-2"})
	require.NoError(t, err)
	require.Len(t, refs, 3)
	refs, err = r.ListSkillPackageReferences(ctx, 7, "", "", "doc", nil)
	require.NoError(t, err)
	require.Len(t, refs, 2)
	require.Equal(t, "Reference", refs[0].DocumentName)
	refs, err = r.ListSkillPackageReferences(ctx, 7, pkg.ID, "", "", []string{})
	require.NoError(t, err)
	require.Empty(t, refs)

	require.NoError(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-2", "doc", false))
	require.NoError(t, r.SetSkillPackageReference(ctx, 7, pkg.ID, "kb-2", "", false))
	refs, err = r.ListSkillPackageReferences(ctx, 7, "", "kb-2", "", nil)
	require.NoError(t, err)
	require.Len(t, refs, 1)
	require.Equal(t, "markdown", refs[0].Source)
	require.NoError(t, catalog.DeleteCatalog(ctx, 7, pkg.ID))
	refs, err = r.ListSkillPackageReferences(ctx, 7, "", "", "", nil)
	require.NoError(t, err)
	require.Empty(t, refs)
}
