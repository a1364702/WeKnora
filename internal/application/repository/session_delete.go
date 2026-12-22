package repository

import (
	"cmp"
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Tencent/WeKnora/internal/types"
)

// DeleteCommittedSessions 仅在所有批次提交成功后返回实际软删除的会话。
func (r *sessionRepository) DeleteCommittedSessions(
	ctx context.Context, tenantID uint64, idsByOwner map[string][]string,
) ([]*types.Session, error) {
	var deleted []*types.Session
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		deleted, err = deleteSessionsTx(tx, tenantID, idsByOwner, tx.NowFunc())
		return err
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

type sessionDeleteTarget struct {
	id, owner string
}

func sessionDeleteTargets(idsByOwner map[string][]string) []sessionDeleteTarget {
	var targets []sessionDeleteTarget
	for owner, ids := range idsByOwner {
		for _, id := range ids {
			if id != "" {
				targets = append(targets, sessionDeleteTarget{id: id, owner: owner})
			}
		}
	}
	// 先按 ID 排序再分批，跨归属也保持会话锁顺序。同一 ID 只会命中当前归属。
	slices.SortFunc(targets, func(a, b sessionDeleteTarget) int {
		return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.owner, b.owner))
	})
	return slices.Compact(targets)
}

func deleteSessionsTx(
	tx *gorm.DB, tenantID uint64, idsByOwner map[string][]string, at time.Time,
) ([]*types.Session, error) {
	returning := clause.Returning{Columns: []clause.Column{
		{Name: "id"},
		{Name: "tenant_id"},
		{Name: "user_id"},
		{Name: "kind"},
		{Name: "owner_auth_source"},
		{Name: "description"},
		{Name: "version"},
		{Name: "deleted_at"},
	}}
	// 每个目标至多绑定两个参数，给 SQLite 的 999 个参数上限留出余量。
	const batchSize = 400
	var deleted []*types.Session
	for batch := range slices.Chunk(sessionDeleteTargets(idsByOwner), batchSize) {
		var rows []*types.Session
		err := tx.Model(&rows).Clauses(returning).
			Where("id IN (?)", sessionDeleteIDs(tx, tenantID, batch)).
			UpdateColumns(map[string]any{
				"deleted_at": at,
				"version":    gorm.Expr("version + 1"),
			}).Error
		if err != nil {
			return nil, err
		}
		deleted = append(deleted, rows...)
	}
	return deleted, nil
}

// sessionDeleteIDs 在加锁时核对原件归属，空归属只匹配旧数据中的 NULL 和空串。
func sessionDeleteIDs(tx *gorm.DB, tenantID uint64, batch []sessionDeleteTarget) *gorm.DB {
	byOwner := make(map[string][]string)
	for _, target := range batch {
		byOwner[target.owner] = append(byOwner[target.owner], target.id)
	}
	scopes := make([]clause.Expression, 0, len(byOwner))
	for owner, ids := range byOwner {
		scopes = append(scopes, gorm.Expr("id IN ? AND COALESCE(user_id, '') = ?", ids, owner))
	}
	return forUpdate(tx.Model(&types.Session{}).
		Select("id").
		Where("tenant_id = ? AND (?)", tenantID, clause.Or(scopes...)).
		Order("id"))
}
