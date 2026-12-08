package repository

import (
	"context"
	"errors"
	"fmt"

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
	if uuid.Validate(projectID) != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	var project types.Project
	err := r.db.WithContext(ctx).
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

// SetSessionProject 只移动本人普通网页会话。移动不改变会话的最近活动时间。
func (r *sessionRepository) SetSessionProject(ctx context.Context, tenantID uint64, userID, sessionID string, projectID *string) error {
	query := r.db.WithContext(ctx).Model(&types.Session{}).
		Where("id = ? AND tenant_id = ? AND user_id = ?", sessionID, tenantID, userID)
	result := query.Where(OrdinaryProjectSessionSQL("sessions")).UpdateColumn("project_id", projectID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return apperrors.NewNotFoundError("session not found")
	}
	return nil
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
