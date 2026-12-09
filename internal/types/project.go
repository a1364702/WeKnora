package types

import "time"

// WorkDir identifies one directory on one device.
type WorkDir struct {
	DeviceID string `json:"device_id"`
	WorkPath string `json:"work_path"`
}

type Project struct {
	ID           string    `json:"id" gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID     uint64    `json:"tenant_id" gorm:"column:tenant_id;not null;index"`
	OwnerUserID  string    `json:"owner_user_id" gorm:"column:owner_user_id;type:varchar(36);not null;index"`
	Name         string    `json:"name" gorm:"column:name;type:varchar(255);not null"`
	CreatedAt    time.Time `json:"created_at" gorm:"column:created_at;not null"`
	UpdatedAt    time.Time `json:"updated_at" gorm:"column:updated_at;not null"`
	SkillURLs    []string  `json:"skill_urls" gorm:"column:skill_urls;serializer:json;type:jsonb;not null"`
	ResourceURLs []string  `json:"resource_urls" gorm:"column:resource_urls;serializer:json;type:jsonb;not null"`
	// WorkDir 的第一项是主目录，其余项是附加目录；数组顺序具有业务含义。
	WorkDir   []WorkDir `json:"work_dir" gorm:"column:work_dir;serializer:json;type:jsonb;not null"`
	IsDeleted bool      `json:"is_deleted" gorm:"column:is_deleted;not null;default:false;index"`
	Sessions  []Session `json:"-" gorm:"foreignKey:ProjectID"`
}
