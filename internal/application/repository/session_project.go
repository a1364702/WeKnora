package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ListProjects 只查询指定空间和用户的项目，空列表返回空数组。
func (r *sessionRepository) ListProjects(ctx context.Context, tenantID uint64, userID string) ([]*types.Project, error) {
	projects := make([]*types.Project, 0)
	err := r.db.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Order("name, id").Find(&projects).Error
	return projects, err
}

// CreateProject 保存项目，并与删除账号流程共用同一把用户行锁。
func (r *sessionRepository) CreateProject(ctx context.Context, project *types.Project) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockLiveWebUser(tx, project.UserID); err != nil {
			return err
		}
		return tx.Create(project).Error
	})
}

// GetProject 将不存在和跨空间、跨用户访问统一视为项目不存在。
func (r *sessionRepository) GetProject(ctx context.Context, tenantID uint64, userID, projectID string) (*types.Project, error) {
	return findOwnedProject(r.db.WithContext(ctx), tenantID, userID, projectID)
}

func findOwnedProject(query *gorm.DB, tenantID uint64, userID, projectID string) (*types.Project, error) {
	if uuid.Validate(projectID) != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	var project types.Project
	err := query.
		Where("id = ? AND tenant_id = ? AND user_id = ?", projectID, tenantID, userID).
		Take(&project).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	if err != nil {
		return nil, err
	}
	return &project, nil
}

// UpdateProject 保持未提供的字段不变，并返回本次修改后的项目。
func (r *sessionRepository) UpdateProject(ctx context.Context, tenantID uint64, userID, projectID string, update types.ProjectUpdate) (*types.Project, error) {
	var project *types.Project
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		project, err = findOwnedProject(forUpdate(tx), tenantID, userID, projectID)
		if err != nil {
			return err
		}
		columns := make([]string, 0, 2)
		if update.Name != nil {
			project.Name = *update.Name
			columns = append(columns, "name")
		}
		if update.ToolPreferences != nil {
			project.ToolPreferences = *update.ToolPreferences
			columns = append(columns, "tool_preferences")
		}
		if len(columns) == 0 {
			return nil
		}
		return tx.Model(project).Select(columns).Updates(project).Error
	})
	if err != nil {
		return nil, err
	}
	return project, nil
}

// DeleteProject 依赖项目外键的 ON DELETE SET NULL 原子解除会话归属，保留消息和产物。
func (r *sessionRepository) DeleteProject(ctx context.Context, tenantID uint64, userID, projectID string) error {
	if uuid.Validate(projectID) != nil {
		return apperrors.NewNotFoundError("project not found")
	}
	result := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND user_id = ?", projectID, tenantID, userID).
		Delete(&types.Project{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return apperrors.NewNotFoundError("project not found")
	}
	return nil
}

// ArchiveProjectSessions 只标记尚未归档的会话，不改变项目归属或最近活动时间。
func (r *sessionRepository) ArchiveProjectSessions(ctx context.Context, tenantID uint64, userID, projectID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := findOwnedProject(forUpdate(tx), tenantID, userID, projectID); err != nil {
			return err
		}
		result := tx.Model(&types.Session{}).
			Where("tenant_id = ? AND user_id = ? AND project_id = ? AND archived_at IS NULL", tenantID, userID, projectID).
			Where(OrdinaryProjectSessionSQL("sessions")).UpdateColumn("archived_at", time.Now().UTC())
		count = result.RowsAffected
		return result.Error
	})
	return count, err
}

// SetSessionArchived 支持恢复已移出项目的会话，重复归档保留最初的时间。
func (r *sessionRepository) SetSessionArchived(ctx context.Context, tenantID uint64, userID, sessionID string, archived bool) error {
	var archivedAt any
	if archived {
		archivedAt = gorm.Expr("COALESCE(archived_at, ?)", time.Now().UTC())
	}
	result := r.db.WithContext(ctx).Model(&types.Session{}).
		Where("id = ? AND tenant_id = ? AND user_id = ?", sessionID, tenantID, userID).
		Where(OrdinaryProjectSessionSQL("sessions")).UpdateColumn("archived_at", archivedAt)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return apperrors.NewNotFoundError("session not found")
	}
	return nil
}

// SetSessionProject 只移动本人普通网页会话。移动不改变会话的最近活动时间。
func (r *sessionRepository) SetSessionProject(ctx context.Context, tenantID uint64, userID, sessionID string, projectID *string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if projectID != nil {
			if _, err := findOwnedProject(forUpdate(tx), tenantID, userID, *projectID); err != nil {
				return err
			}
		}
		result := tx.Model(&types.Session{}).
			Where("id = ? AND tenant_id = ? AND user_id = ?", sessionID, tenantID, userID).
			Where(OrdinaryProjectSessionSQL("sessions")).UpdateColumn("project_id", projectID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return apperrors.NewNotFoundError("session not found")
		}
		return nil
	})
}

// OrdinaryProjectSessionSQL 供项目列表、会话移动与设备任务共用。旧网页会话可能没有来源标记，
// 所以仍排除带内部标记或历史 IM 绑定的会话。table 仅接受调用方代码中的静态别名；归属须另行精确匹配。
func OrdinaryProjectSessionSQL(table string) string {
	return fmt.Sprintf(`%[1]s.kind = '' AND %[1]s.deleted_at IS NULL AND %[1]s.owner_auth_source IN ('', '%[2]s')
		AND ( %[1]s.description IS NULL OR (
			substr(%[1]s.description, 1, length('%[3]s')) <> '%[3]s'
			AND substr(%[1]s.description, 1, length('%[4]s')) <> '%[4]s'))
		AND NOT EXISTS (SELECT 1 FROM im_channel_sessions AS project_ics WHERE project_ics.session_id = %[1]s.id)`,
		table, types.AuthSourceWeb, types.EmbedSessionMarkerPrefix, types.SkillMaintenanceSessionMarker)
}
