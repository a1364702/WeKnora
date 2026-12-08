//go:build !bindings

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const localProjectReadsAvailable = true
const projectUnsafeAttributes = windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

// openProjectReadRoot 仅接受固定 NTFS 卷的普通项目目录。路径只用于授权检查，任务始终从保留的目录句柄打开。
func openProjectReadRoot(dir string) (func(string) (string, bool), func(), error) {
	denied := errors.New("请选择 Windows 本地 NTFS 上的普通项目子目录")
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || !filepath.IsAbs(dir) || !utf8.ValidString(dir) || strings.Contains(dir, "/") {
		return nil, nil, denied
	}
	dir = strings.TrimSuffix(dir, `\`)
	if dir == volume {
		return nil, nil, denied
	}
	parts := strings.Split(dir[3:], `\`)
	if len(parts) < 3 && strings.EqualFold(parts[0], "Users") {
		return nil, nil, denied
	}
	for _, part := range parts {
		if !validProjectComponent(part) {
			return nil, nil, denied
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.EqualFold(dir, filepath.Clean(home)) {
		return nil, nil, denied
	}
	drive, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return nil, nil, denied
	}
	root, err := os.OpenRoot(volume + `\`)
	if err != nil {
		return nil, nil, denied
	}
	defer root.Close()
	volumeAnchor, err := root.Open(".")
	if err != nil {
		return nil, nil, denied
	}
	defer volumeAnchor.Close()
	// 授权目录本身及所有祖先也不能经过重解析，避免先跟随路径再校验。
	anchorHandle, err := openWindowsProjectChild(windows.Handle(volumeAnchor.Fd()), dir[3:], windows.FILE_DIRECTORY_FILE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err != nil {
		return nil, nil, denied
	}
	closeRoot := func() { _ = windows.CloseHandle(anchorHandle) }
	var filesystem [32]uint16
	var info windows.ByHandleFileInformation
	if windows.GetVolumeInformationByHandle(anchorHandle, nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))) != nil || windows.UTF16ToString(filesystem[:]) != "NTFS" ||
		windows.GetFileInformationByHandle(anchorHandle, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&projectUnsafeAttributes != 0 ||
		!sameProjectHandlePath(anchorHandle, dir) {
		closeRoot()
		return nil, nil, denied
	}
	return func(name string) (string, bool) {
		if !validProjectReadPath(name) {
			return "", false
		}
		relative := filepath.FromSlash(name)
		// 由内核相对持有的目录打开，整个路径禁止重解析；共享模式不允许并行写入或替换。
		handle, err := openWindowsProjectChild(anchorHandle, relative, windows.FILE_NON_DIRECTORY_FILE, windows.FILE_SHARE_READ)
		if err != nil {
			return "", false
		}
		file := os.NewFile(uintptr(handle), "project text")
		defer file.Close()
		var opened windows.ByHandleFileInformation
		fileType, err := windows.GetFileType(handle)
		if err != nil || fileType != windows.FILE_TYPE_DISK || windows.GetFileInformationByHandle(handle, &opened) != nil ||
			opened.FileAttributes&(projectUnsafeAttributes|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || opened.NumberOfLinks != 1 ||
			opened.VolumeSerialNumber != info.VolumeSerialNumber || opened.FileSizeHigh != 0 || opened.FileSizeLow > localProjectTextLimit ||
			!sameProjectHandlePath(handle, dir+`\`+relative) {
			return "", false
		}
		data, err := io.ReadAll(io.LimitReader(file, localProjectTextLimit+1))
		if err != nil || len(data) > localProjectTextLimit || !utf8.Valid(data) || bytes.IndexFunc(data, func(value rune) bool {
			return unicode.IsControl(value) && value != '\n' && value != '\r' && value != '\t'
		}) >= 0 || bytes.Contains(data, []byte("PRIVATE KEY-----")) ||
			windows.GetFileInformationByHandle(handle, &opened) != nil || opened.NumberOfLinks != 1 {
			return "", false
		}
		return string(data), true
	}, closeRoot, nil
}

func openWindowsProjectChild(parent windows.Handle, name string, options, sharing uint32) (windows.Handle, error) {
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, &attributes, &windows.IO_STATUS_BLOCK{}, nil, 0, sharing, windows.FILE_OPEN,
		options|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	return handle, err
}

// sameProjectHandlePath 用句柄核对完整名称，拒绝短文件名别名、挂载点和目录重命名后的路径。
func sameProjectHandlePath(handle windows.Handle, expected string) bool {
	var path [4096]uint16
	length, err := windows.GetFinalPathNameByHandle(handle, &path[0], uint32(len(path)), 0)
	if err != nil || length == 0 || length >= uint32(len(path)) {
		return false
	}
	actual := windows.UTF16ToString(path[:length])
	if !strings.EqualFold(actual, `\\?\`+expected) {
		return false
	}
	// 对系统返回的真实名称再次套用权限规则，避免大小写别名跳过敏感目录过滤。
	return len(actual) > 7 && validProjectReadPath(strings.ReplaceAll(actual[7:], `\`, "/"))
}
