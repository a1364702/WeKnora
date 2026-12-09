//go:build !windows && !unix

package workspacefiles

import (
	"io/fs"
	"os"
)

const (
	supportedPlatform = false
	safeOpenFlags     = 0
)

func safePlatformMetadata(_ fs.FileInfo) bool { return false }

func safeHandle(_ *os.File, _ fs.FileInfo) bool { return false }
