package types

type DevicePlatform string

const (
	DevicePlatformWeb     DevicePlatform = "web"
	DevicePlatformIos     DevicePlatform = "ios"
	DevicePlatformDesktop DevicePlatform = "desktop"
	DevicePlatformAndroid DevicePlatform = "android"
	DevicePlatformVm      DevicePlatform = "vm"
)

// 保存设备信息
type DeviceInfo struct {
	// 设备Id
	ID string `json:"device_id" gorm:"column:device_id;"`
	// 设备类型
	Platform DevicePlatform `json:"device_platform" gorm:"column:device_platform;"`
	// 设备名
	Name string `json:"device_name" gorm:"column:device_name;"`
}
