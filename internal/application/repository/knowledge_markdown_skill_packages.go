package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var skillPackageMarkdownParser = goldmark.New(goldmark.WithExtensions(extension.Table)).Parser()

func markdownSkillPackageIDs(markdown string) []string {
	const prefix = "/skill-packages/"
	if !strings.Contains(markdown, prefix) {
		return nil
	}
	root := skillPackageMarkdownParser.Parse(text.NewReader([]byte(markdown)))
	var ids []string
	seen := make(map[string]bool)
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := node.(*ast.Link)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		suffix, ok := strings.CutPrefix(string(link.Destination), prefix)
		if !ok || len(suffix) != 36 {
			return ast.WalkContinue, nil
		}
		if id, err := uuid.Parse(suffix); err == nil {
			canonical := id.String()
			if !seen[canonical] {
				seen[canonical] = true
				ids = append(ids, canonical)
			}
		}
		return ast.WalkContinue, nil
	})
	return ids
}

func (r *knowledgeRepository) CreateManualKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	return r.persistMarkdownKnowledge(ctx, knowledge, true)
}

func (r *knowledgeRepository) UpdateManualKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	if knowledge.ID == "" {
		return ErrKnowledgeNotFound
	}
	return r.persistMarkdownKnowledge(ctx, knowledge, false)
}

func (r *knowledgeRepository) persistMarkdownKnowledge(ctx context.Context, knowledge *types.Knowledge, create bool) error {
	// 从即将写入的元数据取正文，让文档内容和技能包关联使用同一份输入。
	metadata, err := knowledge.ManualMetadata()
	if err != nil {
		return err
	}
	if metadata == nil {
		return errors.New("manual knowledge metadata is required")
	}
	ids := markdownSkillPackageIDs(metadata.Content)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "SHARE"}
		checkKB := func() error {
			var kb types.KnowledgeBase
			err := tx.Clauses(lock).Select("id").Where("id = ? AND tenant_id = ?", knowledge.KnowledgeBaseID, knowledge.TenantID).Take(&kb).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrKnowledgeBaseNotFound
			}
			return err
		}
		postgres := tx.Dialector.Name() == "postgres"
		if postgres {
			if err := checkKB(); err != nil {
				return err
			}
		}
		if create {
			repo := &knowledgeRepository{db: tx}
			if err := repo.CreateKnowledge(ctx, knowledge); err != nil {
				return err
			}
		} else {
			// 只更新当前租户和知识库下仍有效的文档，不补插缺失或已软删除的记录。
			knowledge.ErrorMessage = common.CleanInvalidUTF8(knowledge.ErrorMessage)
			result := tx.Model(knowledge).Where("tenant_id = ? AND knowledge_base_id = ?", knowledge.TenantID, knowledge.KnowledgeBaseID).
				Select("*").Omit(knowledgeUpdateOmissions(knowledge)...).Updates(knowledge)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return ErrKnowledgeNotFound
			}
		}
		// SQLite 先写入以拿到写锁，再检查知识库是否已删除。
		if !postgres {
			if err := checkKB(); err != nil {
				return err
			}
		}

		// 共享写入会把执行范围切到库所属空间。新增关联仍须检查原始操作者，且包与文档必须同属一个空间。
		actorTenant := types.CallerFromContext(ctx).TenantID
		var allowed []string
		if actorTenant != 0 && actorTenant == knowledge.TenantID && len(ids) > 0 {
			if err := tx.Model(&types.TenantSkillCatalogEntity{}).Clauses(lock).
				Where("tenant_id = ? AND id IN ?", actorTenant, ids).Pluck("id", &allowed).Error; err != nil {
				return err
			}
		}

		const table = "document_skill_packages"
		const source = "markdown"
		if !create {
			// 只移除正文中已经消失的 Markdown 关联，保留手动关联和仍在正文中的已有关系。
			stale := tx.Table(table).Where("document_id = ? AND source = ?", knowledge.ID, source)
			if len(ids) > 0 {
				stale = stale.Where("skill_package_id NOT IN ?", ids)
			}
			if err := stale.Delete(&struct{}{}).Error; err != nil {
				return err
			}
		}
		if len(allowed) == 0 {
			return nil
		}
		rows := make([]map[string]any, 0, len(allowed))
		for _, id := range allowed {
			rows = append(rows, map[string]any{"document_id": knowledge.ID, "skill_package_id": id, "source": source})
		}
		return tx.Table(table).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, 200).Error
	})
}
