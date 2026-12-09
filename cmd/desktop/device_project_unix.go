//go:build !bindings && !windows

package main

import "errors"

const localProjectReadsAvailable = false

// openProjectFolder 在非 Windows 平台没有 NTFS 句柄实现，不回退到按路径访问。
func openProjectFolder(string, string) (desktopProjectFolder, error) {
	return desktopProjectFolder{}, errors.New("本地项目只读任务仅支持 Windows 本地 NTFS")
}
