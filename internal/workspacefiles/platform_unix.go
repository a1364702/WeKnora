//go:build unix

package workspacefiles

import (
	"io/fs"
	"os"
	"syscall"
)

const (
	supportedPlatform = true
	safeOpenFlags     = syscall.O_NONBLOCK
)

func safePlatformMetadata(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Stat_t)
	return ok && (info.IsDir() || data.Nlink == 1)
}

func safeHandle(_ *os.File, _ fs.FileInfo) bool { return true }
