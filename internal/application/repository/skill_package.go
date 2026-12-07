package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SkillPackageRelations 管理资料与包的关系；资料权限由调用方检查。
type SkillPackageRelations interface {
	SaveCatalogWithKnowledgeBase(ctx context.Context, row *types.TenantSkillCatalogEntity, kbID string, create bool) error
	ListSkillPackageReferences(ctx context.Context, tenantID uint64, packageID, kbID, documentID string,
		allowedKBs []string) ([]SkillPackageReference, error)
	SetSkillPackageReference(ctx context.Context, tenantID uint64, packageID, kbID, documentID string,
		linked bool) error
}

// SaveCatalogWithKnowledgeBase 把包的目录更新和库级关联一起提交。授权只允许管理员操作同一空间内的库。
func (r *tenantSkillRepository) SaveCatalogWithKnowledgeBase(
	ctx context.Context, row *types.TenantSkillCatalogEntity, kbID string, create bool,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var kb types.KnowledgeBase
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("id = ? AND tenant_id = ?", kbID, row.TenantID).Take(&kb).Error; err != nil {
			return err
		}
		repo := &tenantSkillRepository{db: tx}
		var err error
		if create {
			err = repo.CreateCatalog(ctx, row)
		} else {
			err = repo.UpdateCatalog(ctx, row)
		}
		if err != nil {
			return err
		}
		return tx.Table("knowledge_base_skill_packages").Clauses(clause.OnConflict{DoNothing: true}).
			Create(map[string]any{"knowledge_base_id": kbID, "skill_package_id": row.ID}).Error
	})
}

type SkillPackageReference struct {
	SkillPackageID    string `json:"-"`
	KnowledgeBaseID   string `json:"knowledge_base_id"`
	KnowledgeBaseName string `json:"knowledge_base_name"`
	DocumentID        string `json:"document_id,omitempty"`
	DocumentName      string `json:"document_name,omitempty"`
	Source            string `json:"source"`
}

// ListSkillPackageReferences 统一按库和按包查询。即使软删除与读取同时发生，也只从仍存活的资料取关系。
func (r *tenantSkillRepository) ListSkillPackageReferences(
	ctx context.Context, tenantID uint64, packageID, kbID, documentID string, allowedKBs []string,
) ([]SkillPackageReference, error) {
	var refs []SkillPackageReference
	if allowedKBs != nil && len(allowedKBs) == 0 {
		return refs, nil
	}
	scope := func(db *gorm.DB) *gorm.DB {
		db = db.Joins("JOIN tenant_skill_catalog p ON p.id = r.skill_package_id AND p.tenant_id = kb.tenant_id AND p.deleted_at IS NULL").
			Where("kb.tenant_id = ? AND kb.deleted_at IS NULL", tenantID)
		if packageID != "" {
			db = db.Where("r.skill_package_id = ?", packageID)
		}
		if kbID != "" {
			db = db.Where("kb.id = ?", kbID)
		}
		if allowedKBs != nil {
			db = db.Where("kb.id IN ?", allowedKBs)
		}
		return db
	}

	db := r.db.WithContext(ctx)
	if documentID == "" {
		direct := scope(db.Table("knowledge_base_skill_packages AS r").
			Select("r.skill_package_id, kb.id AS knowledge_base_id, kb.name AS knowledge_base_name, 'direct' AS source").
			Joins("JOIN knowledge_bases kb ON kb.id = r.knowledge_base_id"))
		if err := direct.Order("kb.id").Find(&refs).Error; err != nil {
			return nil, err
		}
	}
	documents := scope(db.Table("document_skill_packages AS r").
		Select("r.skill_package_id, kb.id AS knowledge_base_id, kb.name AS knowledge_base_name, d.id AS document_id, COALESCE(NULLIF(d.title, ''), d.file_name, '') AS document_name, r.source").
		Joins("JOIN knowledges d ON d.id = r.document_id AND d.deleted_at IS NULL").
		Joins("JOIN knowledge_bases kb ON kb.id = d.knowledge_base_id AND kb.tenant_id = d.tenant_id"))
	if documentID != "" {
		documents = documents.Where("d.id = ?", documentID)
	}
	var documentRefs []SkillPackageReference
	if err := documents.Order("kb.id, d.id, r.source").Find(&documentRefs).Error; err != nil {
		return nil, err
	}
	return append(refs, documentRefs...), nil
}

// SetSkillPackageReference 只改库级直接关联或文档手动关联。事务锁住资料和包，避免与软删除交错留下孤立的关系。
func (r *tenantSkillRepository) SetSkillPackageReference(
	ctx context.Context, tenantID uint64, packageID, kbID, documentID string, linked bool,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "SHARE"}
		var kb types.KnowledgeBase
		if err := tx.Clauses(lock).Select("id").Where("id = ? AND tenant_id = ?", kbID, tenantID).Take(&kb).Error; err != nil {
			return err
		}
		var table string
		var row map[string]any
		if documentID == "" {
			table = "knowledge_base_skill_packages"
			row = map[string]any{"knowledge_base_id": kbID, "skill_package_id": packageID}
		} else {
			var document types.Knowledge
			if err := tx.Clauses(lock).Select("id").Where("id = ? AND tenant_id = ? AND knowledge_base_id = ?",
				documentID, tenantID, kbID).Take(&document).Error; err != nil {
				return err
			}
			table = "document_skill_packages"
			row = map[string]any{"document_id": documentID, "skill_package_id": packageID, "source": "manual"}
		}
		var pkg types.TenantSkillCatalogEntity
		if err := tx.Clauses(lock).Select("id").Where("id = ? AND tenant_id = ?", packageID, tenantID).Take(&pkg).Error; err != nil {
			return err
		}
		if linked {
			return tx.Table(table).Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error
		}
		return tx.Table(table).Where(row).Delete(&struct{}{}).Error
	})
}
