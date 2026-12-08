//go:build !bindings && !windows

package main

import "errors"

const localProjectReadsAvailable = false

func openProjectReadRoot(string) (func(string) (string, bool), func(), error) {
	return nil, nil, errors.New("本地项目只读任务仅支持 Windows 本地 NTFS")
}
