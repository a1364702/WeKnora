package service

import (
	"context"
	"errors"
	"strings"
	"unicode"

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
	name, valid := types.NormalizeProjectName(name)
	if !valid {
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

// UpdateProject 只保存名称和工具筛选，不改变项目类型或授予工具权限。
func (s *sessionService) UpdateProject(ctx context.Context, projectID string, update types.ProjectUpdate) (*types.Project, error) {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return nil, err
	}
	if update.Name == nil && update.ToolPreferences == nil {
		return nil, apperrors.NewBadRequestError("name or tool_preferences is required")
	}
	if update.Name != nil {
		name, valid := types.NormalizeProjectName(*update.Name)
		if !valid {
			return nil, apperrors.NewBadRequestError("invalid project name")
		}
		update.Name = &name
	}
	if update.ToolPreferences != nil {
		prefs := *update.ToolPreferences
		prefs.SkillNames, err = normalizeProjectToolIDs(prefs.SkillNames, false)
		if err != nil {
			return nil, err
		}
		prefs.MCPServiceIDs, err = normalizeProjectToolIDs(prefs.MCPServiceIDs, true)
		if err != nil {
			return nil, err
		}
		update.ToolPreferences = &prefs
	}
	return s.sessionRepo.UpdateProject(ctx, tenantID, userID, projectID, update)
}

// normalizeProjectToolIDs 保留 nil 与空数组的不同语义，并限制持久化的筛选项数量和长度。
func normalizeProjectToolIDs(values []string, mcp bool) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	if len(values) > 100 {
		return nil, apperrors.NewBadRequestError("a project tool selection can contain at most 100 entries")
	}
	ids := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		id := strings.TrimSpace(value)
		if id == "" || len(id) > 255 || strings.ContainsFunc(id, unicode.IsControl) || (mcp && uuid.Validate(id) != nil) {
			return nil, apperrors.NewBadRequestError("invalid project tool identifier")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids, nil
}

// DeleteProject 移除本人项目，不删除会话或其中的产物。
func (s *sessionService) DeleteProject(ctx context.Context, projectID string) error {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return err
	}
	return s.sessionRepo.DeleteProject(ctx, tenantID, userID, projectID)
}

// ArchiveProjectSessions 只归档本人项目中的普通网页会话。
func (s *sessionService) ArchiveProjectSessions(ctx context.Context, projectID string) (int64, error) {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return 0, err
	}
	return s.sessionRepo.ArchiveProjectSessions(ctx, tenantID, userID, projectID)
}

// SetSessionArchived 调整本人会话的归档状态，也支持恢复已解除项目归属的会话。
func (s *sessionService) SetSessionArchived(ctx context.Context, sessionID string, archived bool) error {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return err
	}
	if sessionID == "" || strings.ContainsRune(sessionID, 0) {
		return apperrors.NewNotFoundError("session not found")
	}
	return s.sessionRepo.SetSessionArchived(ctx, tenantID, userID, sessionID, archived)
}

// SetSessionProject 移动本人在当前空间下的普通网页会话；传 nil 移出项目。
func (s *sessionService) SetSessionProject(ctx context.Context, sessionID string, projectID *string) error {
	tenantID, userID, err := projectOwner(ctx)
	if err != nil {
		return err
	}
	return s.sessionRepo.SetSessionProject(ctx, tenantID, userID, sessionID, projectID)
}

// applyProjectToolPreferences 仅在本人普通网页会话中收窄 Agent 已允许的技能和 MCP。
func (s *sessionService) applyProjectToolPreferences(ctx context.Context, session *types.Session, config *types.AgentConfig) error {
	if session.ProjectID == nil || session.Kind != "" ||
		(session.OwnerAuthSource != "" && session.OwnerAuthSource != types.AuthSourceWeb) {
		return nil
	}
	tenantID, userID, err := projectOwner(ctx)
	if err != nil || tenantID != session.TenantID || userID != session.UserID {
		return nil
	}
	project, err := s.sessionRepo.GetProject(ctx, tenantID, userID, *session.ProjectID)
	if err != nil {
		var appErr *apperrors.AppError
		if errors.As(err, &appErr) && appErr.Code == apperrors.ErrNotFound {
			return nil
		}
		return err
	}
	prefs := project.ToolPreferences
	if prefs.SkillNames != nil && config.SkillsEnabled {
		config.AllowedSkills = pinPreservingRequestOrder(prefs.SkillNames, config.AllowedSkills)
		config.PinnedSkillNames = intersectPreservingRequestOrder(config.PinnedSkillNames, config.AllowedSkills)
		config.SkillsEnabled = len(config.AllowedSkills) > 0
	}
	if prefs.MCPServiceIDs != nil {
		var allowed []string
		switch config.MCPSelectionMode {
		case "selected":
			allowed = intersectPreservingRequestOrder(prefs.MCPServiceIDs, config.MCPServices)
		case "all":
			allowed = prefs.MCPServiceIDs
		}
		config.MCPSelectionMode = "selected"
		if len(allowed) == 0 {
			config.MCPSelectionMode = "none"
		}
		config.MCPServices = allowed
		config.PinnedMCPServiceIDs = intersectPreservingRequestOrder(config.PinnedMCPServiceIDs, allowed)
	}
	return nil
}
