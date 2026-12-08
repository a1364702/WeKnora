package utils

import (
	"net/url"
	"strings"
)

// ProjectFileStoragePrefix 保留给个人云项目，不允许按租户公开读取。
// 使用短目录名，避免 Windows 为它生成不同的 DOS 短名。
const ProjectFileStoragePrefix = "wkproj"

// ProjectFileStorageScope 从存储路径识别私有项目目录。兼容 URL 编码和 Windows 路径，
// 防止通用下载入口用另一种拼法读取相同文件。空项目编号仍表示命中了保留目录。
func ProjectFileStorageScope(storagePath string) (projectID string, private bool) {
	if decoded, err := url.PathUnescape(storagePath); err == nil {
		storagePath = decoded
	}
	parts := strings.FieldsFunc(storagePath, func(runeValue rune) bool {
		return runeValue == '/' || runeValue == '\\'
	})
	for index, part := range parts {
		if strings.EqualFold(strings.TrimRight(part, ". "), ProjectFileStoragePrefix) {
			if index+1 < len(parts) {
				return parts[index+1], true
			}
			return "", true
		}
	}
	return "", false
}
