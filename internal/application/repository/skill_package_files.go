package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

var ErrSkillPackageRevisionChanged = errors.New("skill package revision changed")

// SkillPackageFile 保存修订中的文件位置。同一未改动文件可被多个修订引用。
type SkillPackageFile struct {
	PackageID  string `gorm:"primaryKey"`
	Revision   int64  `gorm:"primaryKey"`
	Path       string `gorm:"primaryKey"`
	StorageRef string
	Size       int64
}

func (SkillPackageFile) TableName() string { return "skill_package_files" }

type SkillPackageFileRepository interface {
	ListSkillPackageRevisionFiles(ctx context.Context, tenantID uint64, id string, revision int64) ([]SkillPackageFile, error)
	SaveSkillPackageRevision(ctx context.Context, row *types.TenantSkillCatalogEntity, kbID string, create bool, files []SkillPackageFile) error
}

type SkillPackageRepository interface {
	SkillPackageRelations
	SkillPackageFileRepository
}

func NewSkillPackageRepository(db *gorm.DB) SkillPackageRepository {
	return &tenantSkillRepository{db: db}
}

func (r *tenantSkillRepository) ListSkillPackageRevisionFiles(ctx context.Context, tenantID uint64, id string, revision int64) ([]SkillPackageFile, error) {
	var files []SkillPackageFile
	err := r.db.WithContext(ctx).Model(&SkillPackageFile{}).
		Joins("JOIN tenant_skill_catalog p ON p.id = skill_package_files.package_id AND p.deleted_at IS NULL").
		Where("p.tenant_id = ? AND skill_package_files.package_id = ? AND skill_package_files.revision = ?", tenantID, id, revision).
		Order("skill_package_files.path").Find(&files).Error
	return files, err
}

// SaveSkillPackageRevision 在一个事务内写入包和文件目录。并发提交通过目录修订号检查，文件列表不会部分生效。
func (r *tenantSkillRepository) SaveSkillPackageRevision(ctx context.Context, row *types.TenantSkillCatalogEntity, kbID string, create bool, files []SkillPackageFile) error {
	next := *row
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repo := &tenantSkillRepository{db: tx}
		if create {
			next.Revision = 1
		}
		var err error
		switch {
		case kbID != "":
			err = repo.SaveCatalogWithKnowledgeBase(ctx, &next, kbID, create)
		case create:
			err = repo.CreateCatalog(ctx, &next)
		default:
			err = repo.UpdateCatalog(ctx, &next)
		}
		if err != nil {
			return err
		}
		for i := range files {
			files[i].PackageID = next.ID
			files[i].Revision = next.Revision
		}
		return tx.CreateInBatches(files, 100).Error
	})
	if err == nil {
		*row = next
	}
	return err
}
