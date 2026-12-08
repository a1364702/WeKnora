package service

import (
	"context"
	"strings"
	"unicode/utf8"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// projectOwner 只接受以本人身份登录的网页用户。API 密钥、渠道身份和代理执行
// 均不能访问个人项目，管理员也只能使用自己在当前空间下的项目。
func projectOwner(ctx context.Context) (uint64, string, error) {
	caller := types.CallerFromContext(ctx)
	principal, _ := types.PrincipalFromContext(ctx)
	if caller.TenantID == 0 || caller.UserID == "" || principal.Type != types.PrincipalWebUser || principal.ID != caller.UserID ||
		principal.ActingVia != "" || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return 0, "", apperrors.NewForbiddenError("projects require a signed-in user in the current tenant")
	}
	return caller.TenantID, caller.UserID, nil
}

// ListProjects 返回当前用户在当前空间下的个人项目。
func (s *sessionService) ListProjects(ctx context.Context) ([]*types.Project, error) {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return nil, err
	}
	return s.sessionRepo.ListProjects(ctx, tenantID, userID)
}

// CreateProject 创建个人项目，存储类型仅记录选择，不授予文件权限。
func (s *sessionService) CreateProject(ctx context.Context, name, storageMode string) (*types.Project, error) {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 || strings.ContainsRune(name, 0) {
		return nil, apperrors.NewBadRequestError("invalid project name")
	}
	if storageMode != types.ProjectStorageCloud && storageMode != types.ProjectStorageLocal {
		return nil, apperrors.NewBadRequestError("storage_mode must be cloud or local")
	}
	project := &types.Project{
		ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Name: name, StorageMode: storageMode,
	}
	if err := s.sessionRepo.CreateProject(ctx, project); err != nil {
		return nil, err
	}
	return project, nil
}

// GetOwnedProject 只读取本人在当前空间下的项目，管理员也不能读取他人的项目。
func (s *sessionService) GetOwnedProject(ctx context.Context, projectID string) (*types.Project, error) {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return nil, err
	}
	return s.sessionRepo.GetProject(ctx, tenantID, userID, projectID)
}

// SetSessionProject 移动本人在当前空间下的普通网页会话；传 nil 移出项目。
func (s *sessionService) SetSessionProject(ctx context.Context, sessionID string, projectID *string) error {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return err
	}
	if projectID != nil {
		if _, err := s.sessionRepo.GetProject(ctx, tenantID, userID, *projectID); err != nil {
			return err
		}
	}
	return s.sessionRepo.SetSessionProject(ctx, tenantID, userID, sessionID, projectID)
}
