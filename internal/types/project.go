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
}
