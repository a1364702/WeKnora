package types

import (
	"strings"
	"unicode/utf8"
)

const (
	ProjectStorageCloud = "cloud"
	ProjectStorageLocal = "local"
)

// NormalizeProjectName 统一网页项目和桌面目录项目的名称限制。
func NormalizeProjectName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, name != "" && utf8.RuneCountInString(name) <= 255 && !strings.ContainsRune(name, 0)
}

// Project 保存个人项目的资料。文件存储类型仅记录用户的选择。
type Project struct {
	// ID 是服务器生成的项目编号。
	ID string `json:"id" gorm:"type:varchar(36);primaryKey"`
	// TenantID 是项目所在的空间，仅用于隔离数据。
	TenantID uint64 `json:"-" gorm:"not null;index:idx_projects_owner"`
	// UserID 是项目所属的用户，仅用于隔离数据。
	UserID string `json:"-" gorm:"type:varchar(36);not null;index:idx_projects_owner"`
	// Name 是项目在界面上显示的名称。
	Name string `json:"name" gorm:"type:varchar(255);not null"`
	// StorageMode 记录用户选择将文件放在云端或本机。
	StorageMode string `json:"storage_mode" gorm:"type:varchar(8);not null"`
	// ToolPreferences 是项目会话在 Agent 配置之上使用的筛选条件。
	ToolPreferences ProjectToolPreferences `json:"tool_preferences" gorm:"serializer:json;type:text;not null;default:'{}'"`
}

// ProjectToolPreferences 只收窄已授权的工具。nil 表示沿用 Agent 配置，空数组表示禁用该类工具。
type ProjectToolPreferences struct {
	SkillNames    []string `json:"skill_names"`
	MCPServiceIDs []string `json:"mcp_service_ids"`
}

// ProjectUpdate 描述可独立修改的项目字段；非 nil 的 ToolPreferences 替换整组偏好。
type ProjectUpdate struct {
	Name            *string                 `json:"name"`
	ToolPreferences *ProjectToolPreferences `json:"tool_preferences"`
}
