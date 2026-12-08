package repository

import (
	"context"
	"errors"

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
		Where("id = ? AND tenant_id = ? AND user_id = ? AND kind = ''", sessionID, tenantID, userID)
	result := projectWebSessions(query, "sessions").UpdateColumn("project_id", projectID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return apperrors.NewNotFoundError("session not found")
	}
	return nil
}

// projectWebSessions 排除 API、嵌入、IM 和内部会话。旧网页会话可能没有来源标记，
// 因此仍检查描述与历史 IM 绑定；调用方必须另行精确限制空间和用户。
func projectWebSessions(query *gorm.DB, table string) *gorm.DB {
	return query.Where(table+".owner_auth_source IN ('', ?)", types.AuthSourceWeb).
		Where("("+table+".description IS NULL OR ("+table+".description NOT LIKE ? AND "+table+".description NOT LIKE ?))",
			types.EmbedSessionMarkerPrefix+"%", types.SkillMaintenanceSessionMarker+"%").
		Where("NOT EXISTS (SELECT 1 FROM im_channel_sessions AS project_ics WHERE project_ics.session_id = " + table + ".id)")
}
