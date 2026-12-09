// Package workspacefiles 提供由本机显式授权的文本文件操作，不依赖项目或命令解释器。
package workspacefiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	OpListDirectory = "list_directory"
	OpListFiles     = "list_files"
	OpReadFile      = "read_file"
	OpWriteFile     = "write_file"

	ModeCreate = "create"
	ModeUpdate = "update"

	MaxTextBytes   = 1 << 20
	MaxListEntries = 200
	maxListScan    = 4096
	maxListDepth   = 32
	maxPathBytes   = 4096
)

// Input 是一项文件操作的参数。列表的空路径表示工作目录；行号从 1 开始，0 表示不限起止，结束行包含在结果中。
// Pattern 仅供 list_files 使用，采用 path.Match 语法；不含 / 时匹配文件名，否则匹配相对所列目录的路径。
type Input struct {
	Path      string `json:"path"`
	Pattern   string `json:"pattern,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	Content   string `json:"content,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// Entry 表示普通文件或目录，类型为 file 或 directory；目录的 Size 为 0。
type Entry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// Result 的路径使用 / 分隔。相对请求返回相对工作目录的路径，绝对请求返回绝对路径。
// 不适用的字段使用零值；成功的空列表返回 []，空读取的行号为 0。
type Result struct {
	Path         string  `json:"path"`
	Entries      []Entry `json:"entries"`
	Truncated    bool    `json:"truncated"`
	Content      string  `json:"content"`
	StartLine    int     `json:"start_line"`
	EndLine      int     `json:"end_line"`
	BytesWritten int     `json:"bytes_written"`
}

const (
	CodeInvalidOperation = "invalid_operation"
	CodeInvalidInput     = "invalid_input"
	CodeInvalidPath      = "invalid_path"
	CodeOutsideRoot      = "outside_root"
	CodeNotFound         = "not_found"
	CodeAlreadyExists    = "already_exists"
	CodeNotDirectory     = "not_directory"
	CodeNotRegularFile   = "not_regular_file"
	CodeUnsafeFile       = "unsafe_file"
	CodeNotText          = "not_text"
	CodeTooLarge         = "too_large"
	CodePermissionDenied = "permission_denied"
	CodeCanceled         = "canceled"
	CodeClosed           = "closed"
	CodeIO               = "io_error"
	CodeUnsupported      = "unsupported_platform"
)

// Error 是可供调用方分类的稳定错误。不回传包含本机路径的底层系统错误。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	cause   error
}

func (err *Error) Error() string { return err.Message }

// Unwrap 仅保留上下文取消或超时的原因。
func (err *Error) Unwrap() error { return err.cause }

type allowedRoot struct {
	path string
	root *os.Root
}

// Workspace 持有本机授权目录的 OS 句柄。必须使用 Open 创建并在用完后关闭。
type Workspace struct {
	mu     sync.RWMutex
	closed bool
	cwd    string
	roots  []allowedRoot
}

// Open 仅接受由可信本机调用方显式提供的绝对目录；工作目录必须在某个授权根内。
// 授权根以打开时的目录为准，不因同路径随后被替换而重新授予权限。os.Root 不是挂载隔离机制，
// 因此授权方还须信任所授权的文件系统和挂载布局。工作目录不会隐式授予任何权限。
func Open(workingDirectory string, allowedRoots ...string) (*Workspace, error) {
	if !supportedPlatform {
		return nil, failure(CodeUnsupported, "Workspace files are not supported on this platform.")
	}
	if len(allowedRoots) == 0 {
		return nil, failure(CodeInvalidInput, "Configure at least one authorized workspace root.")
	}
	if !validPath(workingDirectory) || !filepath.IsAbs(workingDirectory) {
		return nil, failure(CodeInvalidPath, "The working directory must be a safe absolute path.")
	}

	workspace := &Workspace{cwd: filepath.Clean(workingDirectory)}
	for _, name := range allowedRoots {
		if !validPath(name) || !filepath.IsAbs(name) {
			_ = workspace.Close()
			return nil, failure(CodeInvalidPath, "Workspace roots must be safe absolute paths.")
		}
		name = filepath.Clean(name)
		root, err := os.OpenRoot(name)
		if err != nil {
			_ = workspace.Close()
			return nil, fileError(err)
		}
		workspace.roots = append(workspace.roots, allowedRoot{path: name, root: root})
		if _, err := lookup(root, ".", true); err != nil {
			_ = workspace.Close()
			return nil, err
		}
	}

	root, relative, _, err := workspace.resolve(workspace.cwd)
	if err == nil {
		_, err = lookup(root, relative, true)
	}
	if err != nil {
		_ = workspace.Close()
		return nil, err
	}
	return workspace, nil
}

// Close 等待执行中的操作结束后释放根目录句柄；可重复调用。
func (workspace *Workspace) Close() error {
	workspace.mu.Lock()
	defer workspace.mu.Unlock()
	workspace.closed = true
	var closeErr error
	for _, allowed := range workspace.roots {
		if err := allowed.root.Close(); err != nil && closeErr == nil {
			closeErr = fileError(err)
		}
	}
	workspace.roots = nil
	return closeErr
}

// Execute 在已授权的根目录内执行文件操作。请求不能更改工作目录或授权根。
func (workspace *Workspace) Execute(ctx context.Context, operation string, input Input) (Result, error) {
	if operation == OpWriteFile {
		workspace.mu.Lock()
		defer workspace.mu.Unlock()
	} else {
		workspace.mu.RLock()
		defer workspace.mu.RUnlock()
	}
	if workspace.closed {
		return Result{}, failure(CodeClosed, "The workspace is closed.")
	}
	if err := contextError(ctx); err != nil {
		return Result{}, err
	}
	listing := operation == OpListDirectory || operation == OpListFiles
	if !listing && operation != OpReadFile && operation != OpWriteFile {
		return Result{}, failure(CodeInvalidOperation, "Unknown workspace file operation.")
	}
	if (operation != OpListFiles && input.Pattern != "") ||
		(operation != OpReadFile && (input.StartLine != 0 || input.EndLine != 0)) ||
		(operation != OpWriteFile && (input.Mode != "" || input.Content != "")) {
		return Result{}, failure(CodeInvalidInput, "The input contains fields for a different file operation.")
	}
	if listing && input.Path == "" {
		input.Path = "."
	}
	root, relative, display, err := workspace.resolve(input.Path)
	if err != nil {
		return Result{}, err
	}
	switch operation {
	case OpListDirectory, OpListFiles:
		return list(ctx, root, relative, display, operation == OpListFiles, input.Pattern)
	case OpReadFile:
		return read(ctx, root, relative, display, input.StartLine, input.EndLine)
	default:
		return write(ctx, root, relative, display, input.Mode, input.Content)
	}
}

func (workspace *Workspace) resolve(name string) (*os.Root, string, string, error) {
	if !validPath(name) {
		return nil, "", "", failure(CodeInvalidPath, "Use a safe relative or authorized absolute path.")
	}
	abs := filepath.Clean(name)
	display := filepath.ToSlash(abs)
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(workspace.cwd, abs)
	}
	if len(abs) > maxPathBytes {
		return nil, "", "", failure(CodeInvalidPath, "The workspace path is too long.")
	}
	var selected *os.Root
	var relative string
	var longest int
	for _, allowed := range workspace.roots {
		rel, err := filepath.Rel(allowed.path, abs)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && len(allowed.path) > longest {
			selected, relative, longest = allowed.root, rel, len(allowed.path)
		}
	}
	if selected == nil {
		return nil, "", "", failure(CodeOutsideRoot, "The path is outside the authorized workspace roots.")
	}
	return selected, relative, display, nil
}

func validPath(name string) bool {
	if name == "" || len(name) > maxPathBytes || !utf8.ValidString(name) {
		return false
	}
	volume := filepath.VolumeName(name)
	if runtime.GOOS == "windows" {
		if volume != "" && (len(volume) != 2 || !filepath.IsAbs(name)) {
			return false
		}
		if volume == "" && os.IsPathSeparator(name[0]) {
			return false
		}
		name = filepath.ToSlash(name[len(volume):])
	} else if strings.ContainsRune(name, '\\') {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part != "" && part != "." && !validComponent(part) {
			return false
		}
	}
	return true
}

func validComponent(name string) bool {
	if name == ".." || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "/\\:") {
		return false
	}
	for _, char := range name {
		if char < 32 || char == 127 {
			return false
		}
	}
	if runtime.GOOS != "windows" {
		return true
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.TrimRight(stem, " ")
	return filepath.IsLocal(name) && (stem == "" || filepath.IsLocal(stem)) &&
		!strings.ContainsAny(name, `<>"|?*`) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ")
}

// lookup 检查链接和特殊类型，实际打开仍必须经 os.Root，不能依赖这些查询防止并发换链逃逸。
func lookup(root *os.Root, relative string, directory bool) (fs.FileInfo, error) {
	prefix := ""
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		prefix = filepath.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if err != nil {
			return nil, fileError(err)
		}
		if !safeMetadata(info) {
			return nil, failure(CodeUnsafeFile, "Links and special files are not allowed.")
		}
		if prefix == relative {
			if directory && !info.IsDir() {
				return nil, failure(CodeNotDirectory, "The path is not a directory.")
			}
			if !directory && !info.Mode().IsRegular() {
				return nil, failure(CodeNotRegularFile, "The path is not a regular file.")
			}
			return info, nil
		}
		if !info.IsDir() {
			return nil, failure(CodeNotDirectory, "A path component is not a directory.")
		}
	}
	return nil, failure(CodeInvalidPath, "The workspace path is invalid.")
}

func safeMetadata(info fs.FileInfo) bool {
	return (info.Mode().Type() == fs.ModeDir || info.Mode().IsRegular()) && safePlatformMetadata(info)
}

func failure(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func contextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return &Error{Code: CodeCanceled, Message: "The workspace operation was canceled.", cause: err}
	}
	return nil
}

func fileError(err error) *Error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return failure(CodeNotFound, "The workspace path does not exist.")
	case errors.Is(err, fs.ErrExist):
		return failure(CodeAlreadyExists, "The workspace path already exists.")
	case errors.Is(err, fs.ErrPermission):
		return failure(CodePermissionDenied, "Permission to access the workspace path was denied.")
	case errors.Is(err, fs.ErrInvalid):
		return failure(CodeInvalidPath, "The workspace path is invalid.")
	default:
		return failure(CodeIO, "The workspace filesystem operation failed.")
	}
}
