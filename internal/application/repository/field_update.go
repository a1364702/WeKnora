package repository

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// fieldUpdate 由仓储显式登记可修改列，所有条件和赋值在同一条 UPDATE 中执行。
// 适用于把历史 NULL 按 Go 零值读取的标量列。
type fieldUpdate struct {
	query     *gorm.DB
	values    map[string]any
	fields    []string
	conflicts apperrors.FieldConflicts
}

func newFieldUpdate(query *gorm.DB) *fieldUpdate {
	return &fieldUpdate{query: query, values: make(map[string]any)}
}

func compareField[T comparable](u *fieldUpdate, column string, current T, change *types.Change[T]) {
	if change == nil {
		return
	}
	if current != change.New && current != change.Old {
		if u.conflicts == nil {
			u.conflicts = make(apperrors.FieldConflicts)
		}
		u.conflicts[column] = apperrors.FieldConflict{Current: current}
		return
	}

	// 已达目标的列也参与条件检查，防止其在其他列落库前再次变化。
	var zero T
	u.query = u.query.Where("COALESCE(?, ?) = ?", clause.Column{Name: column}, zero, current)
	if current != change.New {
		u.values[column] = change.New
		u.fields = append(u.fields, column)
	}
}
