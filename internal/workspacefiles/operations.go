package workspacefiles

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func list(ctx context.Context, root *os.Root, relative, display string, recursive bool, pattern string) (Result, error) {
	if len(pattern) > maxPathBytes || !utf8.ValidString(pattern) || strings.ContainsRune(pattern, 0) {
		return Result{}, failure(CodeInvalidInput, "The file pattern is invalid.")
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return Result{}, failure(CodeInvalidInput, "The file pattern is invalid.")
	}
	initial, err := lookup(root, relative, true)
	if err != nil {
		return Result{}, err
	}

	result := Result{Path: display, Entries: make([]Entry, 0)}
	scanned := 0
	stopped := false
	var walk func(string, string, int, fs.FileInfo) error
	walk = func(dir, suffix string, depth int, expected fs.FileInfo) error {
		file, err := openChecked(root, dir, os.O_RDONLY, expected)
		if err != nil {
			return err
		}
		defer file.Close()
		for {
			if err := contextError(ctx); err != nil {
				return err
			}
			names, err := file.Readdirnames(min(64, maxListScan-scanned+1))
			if err != nil && err != io.EOF {
				return fileError(err)
			}
			for _, name := range names {
				if scanned == maxListScan {
					stopped = true
					return nil
				}
				scanned++
				if !validComponent(name) {
					continue
				}
				child := filepath.Join(dir, name)
				childSuffix := path.Join(suffix, name)
				childDisplay := path.Join(display, childSuffix)
				if len(child) > maxPathBytes || len(childDisplay) > maxPathBytes {
					result.Truncated = true
					continue
				}
				info, statErr := root.Lstat(child)
				if errors.Is(statErr, fs.ErrNotExist) {
					continue
				}
				if statErr != nil {
					return fileError(statErr)
				}
				if !safeMetadata(info) {
					continue
				}
				if recursive && info.IsDir() {
					if depth == maxListDepth {
						result.Truncated = true
						continue
					}
					if err := walk(child, childSuffix, depth+1, info); err != nil {
						return err
					}
					if stopped {
						return nil
					}
					continue
				}
				if pattern != "" {
					matchName := name
					if strings.ContainsRune(pattern, '/') {
						matchName = childSuffix
					}
					if matched, _ := path.Match(pattern, matchName); !matched {
						continue
					}
				}
				if len(result.Entries) == MaxListEntries {
					stopped = true
					return nil
				}
				entry := Entry{Path: childDisplay, Name: name, Type: "file", Size: info.Size()}
				if info.IsDir() {
					entry.Type, entry.Size = "directory", 0
				}
				result.Entries = append(result.Entries, entry)
			}
			if err == io.EOF {
				return nil
			}
		}
	}
	if err := walk(relative, "", 0, initial); err != nil {
		return Result{}, err
	}
	result.Truncated = result.Truncated || stopped
	slices.SortFunc(result.Entries, func(left, right Entry) int { return strings.Compare(left.Path, right.Path) })
	return result, nil
}

func read(ctx context.Context, root *os.Root, relative, display string, start, end int) (Result, error) {
	if start < 0 || end < 0 || (end != 0 && end < start) {
		return Result{}, failure(CodeInvalidInput, "Use an ordered, 1-based line range; zero leaves a bound open.")
	}
	info, err := lookup(root, relative, false)
	if err != nil {
		return Result{}, err
	}
	file, err := openChecked(root, relative, os.O_RDONLY, info)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	content, err := readText(ctx, file)
	if err != nil {
		return Result{}, err
	}

	result := Result{Path: display}
	start = max(start, 1)
	var begin, finish int
	for offset, line := 0, 1; offset < len(content) && (end == 0 || line <= end); line++ {
		length := strings.IndexByte(content[offset:], '\n') + 1
		if length == 0 {
			length = len(content) - offset
		}
		if line == start {
			begin, result.StartLine = offset, line
		}
		if line >= start {
			finish, result.EndLine = offset+length, line
		}
		offset += length
	}
	result.Content = content[begin:finish]
	return result, nil
}

func write(ctx context.Context, root *os.Root, relative, display, mode, content string) (Result, error) {
	if mode != ModeCreate && mode != ModeUpdate {
		return Result{}, failure(CodeInvalidInput, "Set write mode explicitly to create or update.")
	}
	if err := checkText(content); err != nil {
		return Result{}, err
	}

	var file *os.File
	if mode == ModeCreate {
		if _, err := lookup(root, filepath.Dir(relative), true); err != nil {
			return Result{}, err
		}
		if _, statErr := root.Lstat(relative); statErr == nil {
			return Result{}, failure(CodeAlreadyExists, "The workspace path already exists.")
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return Result{}, fileError(statErr)
		}
		if err := contextError(ctx); err != nil {
			return Result{}, err
		}
		var err error
		file, err = root.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL|safeOpenFlags, 0600)
		if err != nil {
			return Result{}, fileError(err)
		}
	} else {
		info, err := lookup(root, relative, false)
		if err != nil {
			return Result{}, err
		}
		file, err = openChecked(root, relative, os.O_RDWR, info)
		if err != nil {
			return Result{}, err
		}
		if _, err := readText(ctx, file); err != nil {
			_ = file.Close()
			return Result{}, err
		}
		if err := contextError(ctx); err != nil {
			_ = file.Close()
			return Result{}, err
		}
	}

	// 更新使用经校验的现有句柄，不为消失的目标创建文件，也不承诺原子替换。
	written, err := file.WriteAt([]byte(content), 0)
	if err == nil && mode == ModeUpdate {
		err = file.Truncate(int64(written))
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Result{}, fileError(err)
	}
	return Result{Path: display, BytesWritten: written}, nil
}

func openChecked(root *os.Root, relative string, flags int, expected fs.FileInfo) (*os.File, error) {
	file, err := root.OpenFile(relative, flags|safeOpenFlags, 0)
	if err != nil {
		return nil, fileError(err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fileError(err)
	}
	if !safeMetadata(info) || !safeHandle(file, info) || !os.SameFile(expected, info) {
		_ = file.Close()
		return nil, failure(CodeUnsafeFile, "The workspace path changed or is not an ordinary file or directory.")
	}
	return file, nil
}

func readText(ctx context.Context, file *os.File) (string, error) {
	if err := contextError(ctx); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxTextBytes+1))
	if err != nil {
		return "", fileError(err)
	}
	if err := contextError(ctx); err != nil {
		return "", err
	}
	content := string(data)
	if err := checkText(content); err != nil {
		return "", err
	}
	return content, nil
}

func checkText(content string) error {
	if len(content) > MaxTextBytes {
		return failure(CodeTooLarge, "Workspace text exceeds the byte limit.")
	}
	if !utf8.ValidString(content) || strings.ContainsFunc(content, func(char rune) bool {
		return unicode.IsControl(char) && char != '\n' && char != '\r' && char != '\t'
	}) {
		return failure(CodeNotText, "Workspace files must be UTF-8 text without binary control characters.")
	}
	return nil
}
