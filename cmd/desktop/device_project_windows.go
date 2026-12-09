//go:build !bindings

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const localProjectReadsAvailable = true

const (
	projectUnsafeAttributes = windows.FILE_ATTRIBUTE_REPARSE_POINT |
		windows.FILE_ATTRIBUTE_OFFLINE |
		windows.FILE_ATTRIBUTE_RECALL_ON_OPEN |
		windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
	projectListScanLimit  = 501 // 限制单次枚举的工作量，包括被过滤的子项。
	projectListEntryLimit = 100 // 限制回传云端的名称数。
)

var (
	projectShell                  = windows.NewLazySystemDLL("shell32.dll")
	projectFolderPIDL             = projectShell.NewProc("ILCreateFromPathW")
	projectFreePIDL               = projectShell.NewProc("ILFree")
	projectOpenExplorerFolder     = projectShell.NewProc("SHOpenFolderAndSelectItems")
	projectCOM                    = windows.NewLazySystemDLL("ole32.dll")
	projectCOMInitializeApartment = projectCOM.NewProc("CoInitializeEx")
	projectCOMUninitialize        = projectCOM.NewProc("CoUninitialize")
)

// openProjectFolder 仅接受固定 NTFS 卷的普通项目子目录。空身份仅用于首次授权；
// 恢复持久授权时须传入已记录的身份，防止同路径的新目录继承权限。
func openProjectFolder(dir, expectedIdentity string) (desktopProjectFolder, error) {
	denied := errors.New("请选择 Windows 本地 NTFS 上的普通项目子目录")
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || !filepath.IsAbs(dir) || !utf8.ValidString(dir) || strings.Contains(dir, "/") {
		return desktopProjectFolder{}, denied
	}
	dir = strings.TrimSuffix(dir, `\`)
	if dir == volume {
		return desktopProjectFolder{}, denied
	}

	// 不允许授权用户配置目录、用户目录根或受限名称，即便系统允许读取。
	parts := strings.Split(dir[3:], `\`)
	if len(parts) < 3 && strings.EqualFold(parts[0], "Users") {
		return desktopProjectFolder{}, denied
	}
	for _, part := range parts {
		if !validProjectComponent(part) {
			return desktopProjectFolder{}, denied
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.EqualFold(dir, filepath.Clean(home)) {
		return desktopProjectFolder{}, denied
	}

	drive, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return desktopProjectFolder{}, denied
	}
	root, err := os.OpenRoot(volume + `\`)
	if err != nil {
		return desktopProjectFolder{}, denied
	}
	defer root.Close()
	volumeAnchor, err := root.Open(".")
	if err != nil {
		return desktopProjectFolder{}, denied
	}
	defer volumeAnchor.Close()

	// 授权目录本身及所有祖先也不能经过重解析，避免先跟随路径再校验。
	anchorHandle, err := openWindowsProjectChild(windows.Handle(volumeAnchor.Fd()), dir[3:], windows.FILE_DIRECTORY_FILE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err != nil {
		return desktopProjectFolder{}, denied
	}
	closeRoot := func() { _ = windows.CloseHandle(anchorHandle) }

	var filesystem [32]uint16
	var info windows.ByHandleFileInformation
	if windows.GetVolumeInformationByHandle(anchorHandle, nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))) != nil ||
		windows.UTF16ToString(filesystem[:]) != "NTFS" ||
		windows.GetFileInformationByHandle(anchorHandle, &info) != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 ||
		info.FileAttributes&projectUnsafeAttributes != 0 ||
		!sameProjectHandlePath(anchorHandle, dir) {
		closeRoot()
		return desktopProjectFolder{}, denied
	}
	identity := fmt.Sprintf("%08x:%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	if expectedIdentity != "" && expectedIdentity != identity {
		closeRoot()
		return desktopProjectFolder{}, errors.New("项目目录的身份已变化，请重新授权")
	}

	// 读取只接受同卷的单链接文本；先查句柄元数据，再检查实际读到的内容。
	read := func(name string) (string, bool) {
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
		if err != nil || fileType != windows.FILE_TYPE_DISK ||
			windows.GetFileInformationByHandle(handle, &opened) != nil ||
			opened.FileAttributes&(projectUnsafeAttributes|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
			opened.NumberOfLinks != 1 || opened.VolumeSerialNumber != info.VolumeSerialNumber ||
			opened.FileSizeHigh != 0 || opened.FileSizeLow > localProjectTextLimit ||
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
	}

	// 枚举只返回符合策略的直接子项名称，不递归、不读内容、不跟随链接。
	list := func(name string) ([]desktopFolderEntry, bool, bool) {
		if name != "." && !validProjectReadPath(name) {
			return nil, false, false
		}
		relative := filepath.FromSlash(name)
		var handle windows.Handle
		var err error
		if name == "." {
			// 枚举结束时只关闭其副本，不释放后续操作共用的根句柄。
			process := windows.CurrentProcess()
			err = windows.DuplicateHandle(process, anchorHandle, process, &handle, 0, false, windows.DUPLICATE_SAME_ACCESS)
		} else {
			handle, err = openWindowsProjectChild(anchorHandle, relative, windows.FILE_DIRECTORY_FILE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
		}
		if err != nil {
			return nil, false, false
		}
		folder := os.NewFile(uintptr(handle), "project directory")
		defer folder.Close()

		var opened windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(handle, &opened) != nil ||
			opened.FileAttributes&projectUnsafeAttributes != 0 ||
			opened.VolumeSerialNumber != info.VolumeSerialNumber ||
			!sameProjectHandlePath(handle, filepath.Join(dir, relative)) {
			return nil, false, false
		}

		items, err := folder.ReadDir(projectListScanLimit)
		if err != nil && err != io.EOF {
			return nil, false, false
		}
		entries := make([]desktopFolderEntry, 0)
		for _, item := range items {
			if len(item.Name()) > 255 || !validProjectReadPath(item.Name()) || strings.Contains(item.Name(), "/") {
				continue
			}
			stat, err := item.Info()
			if err != nil {
				continue
			}
			data, ok := stat.Sys().(*syscall.Win32FileAttributeData)
			if !ok || data.FileAttributes&projectUnsafeAttributes != 0 || (!stat.IsDir() && !stat.Mode().IsRegular()) {
				continue
			}
			if len(entries) == projectListEntryLimit {
				return entries, true, true
			}
			kind := "file"
			if stat.IsDir() {
				kind = "directory"
			}
			entries = append(entries, desktopFolderEntry{Name: item.Name(), Kind: kind})
		}
		return entries, len(items) >= projectListScanLimit, true
	}

	// 仍持有核验过的目录句柄；只把文件系统目录交给资源管理器，不经通用 Shell 动词分派。
	browse := func() error {
		if !sameProjectHandlePath(anchorHandle, dir) || strings.Contains(dir, ".{") {
			return denied
		}
		path, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return denied
		}
		failed := errors.New("无法在资源管理器中打开项目目录")
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		const apartmentThreaded = 2
		if result, _, _ := projectCOMInitializeApartment.Call(0, apartmentThreaded); int32(result) < 0 {
			return failed
		}
		defer projectCOMUninitialize.Call()
		item, _, _ := projectFolderPIDL.Call(uintptr(unsafe.Pointer(path)))
		if item == 0 {
			return failed
		}
		defer projectFreePIDL.Call(item)
		if !sameProjectHandlePath(anchorHandle, dir) {
			return denied
		}
		if result, _, _ := projectOpenExplorerFolder.Call(item, 0, 0, 0); int32(result) < 0 {
			return failed
		}
		return nil
	}

	return desktopProjectFolder{identity: identity, read: read, list: list, browse: browse, close: closeRoot}, nil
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
