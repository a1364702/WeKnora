package workspacefiles

import (
	"io/fs"
	"os"
	"syscall"
)

const (
	supportedPlatform           = true
	safeOpenFlags               = 0x00100000
	fileAttributeOffline        = 0x00001000
	fileAttributeRecallOnOpen   = 0x00040000
	fileAttributeRecallOnAccess = 0x00400000
	unsafeAttributes            = syscall.FILE_ATTRIBUTE_REPARSE_POINT | fileAttributeOffline |
		fileAttributeRecallOnOpen | fileAttributeRecallOnAccess
)

func safePlatformMetadata(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&unsafeAttributes == 0
}

// 句柄检查不读取文件内容；拒绝设备、离线/召回文件及可能指向根外数据的多链接普通文件。
func safeHandle(file *os.File, info fs.FileInfo) bool {
	handle := syscall.Handle(file.Fd())
	var metadata syscall.ByHandleFileInformation
	fileType, err := syscall.GetFileType(handle)
	return err == nil && fileType == syscall.FILE_TYPE_DISK &&
		syscall.GetFileInformationByHandle(handle, &metadata) == nil &&
		metadata.FileAttributes&unsafeAttributes == 0 && (info.IsDir() || metadata.NumberOfLinks == 1)
}
