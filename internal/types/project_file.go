package types

import "time"

// ProjectFile 保存云项目文件的显示信息和服务端定位信息。
type ProjectFile struct {
	// ID 是服务端生成的文件编号，同名文件也有不同编号。
	ID string `json:"id" gorm:"type:varchar(36);primaryKey"`
	// ProjectID 用于将列表和下载限定在所属项目。
	ProjectID string `json:"-" gorm:"type:varchar(36);not null"`
	// Name 是上传时的显示名，仅用于列表和下载附件名。
	Name string `json:"name" gorm:"type:varchar(255);not null"`
	// Size 是文件内容的字节数。
	Size int64 `json:"size" gorm:"not null"`
	// CreatedAt 是文件上传时间。
	CreatedAt time.Time `json:"created_at"`
	// StorageRef 指向存储目录中登记的资源，仅供服务器查找实际存储实例和字节。
	StorageRef string `json:"-" gorm:"not null"`
}
