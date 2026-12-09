//go:build !bindings

package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const localProjectTextLimit = 64 << 10

// desktopProjectFolder 的操作共享一份已验证的目录句柄，调用方用完后必须释放句柄。
type desktopProjectFolder struct {
	identity string                                          // 从句柄取得的卷和目录身份，用于重新打开时复核授权。
	read     func(string) (string, bool)                     // 只读受限的相对路径，失败不返回内容。
	list     func(string) ([]desktopFolderEntry, bool, bool) // 返回直接子项、是否截断、操作是否成功；"." 表示根目录。
	browse   func() error                                    // 在系统文件管理器中打开同一个经核验的根目录。
	close    func()                                          // 释放根句柄，此后不得再读或枚举。
}

type desktopFolderEntry struct {
	Name string `json:"name"` // 直接子项的名称。
	Kind string `json:"kind"` // 枚举结果类型：file 或 directory。
}

func validProjectComponent(part string) bool {
	if part == "" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "$") || strings.TrimSpace(part) != part || strings.HasSuffix(part, ".") || strings.ContainsAny(part, `<>:"\|?*~`) || strings.ContainsFunc(part, unicode.IsControl) {
		return false
	}
	stem, _, _ := strings.Cut(strings.ToLower(part), ".")
	stem = strings.TrimSpace(stem)
	switch stem {
	case "con", "prn", "aux", "nul", "conin$", "conout$", "windows", "programdata", "program files", "program files (x86)", "system volume information", "appdata", "local settings", "keychains", "ssh", "gpg", "aws", "azure", "kube", "vault", "sam", "ntuser", "shadow", "passwd", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
		return false
	}
	if strings.HasPrefix(stem, "com") || strings.HasPrefix(stem, "lpt") {
		if digits := stem[3:]; len([]rune(digits)) == 1 && strings.Contains("0123456789¹²³", digits) {
			return false
		}
	}
	return !strings.Contains(stem, "credential") && !strings.Contains(stem, "secret") && !strings.Contains(stem, "password") &&
		!strings.HasPrefix(stem, "token") && !strings.Contains(stem, "api_key") && !strings.Contains(stem, "apikey")
}

func validProjectReadPath(name string) bool {
	if !utf8.ValidString(name) || len(name) > 1024 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !validProjectComponent(part) {
			return false
		}
	}
	base := name[strings.LastIndexByte(name, '/')+1:]
	extension := strings.ToLower(base[strings.LastIndexByte(base, '.')+1:])
	switch extension {
	case "pem", "key", "pfx", "p12", "ppk", "kdbx", "sqlite", "db", "crt", "cer":
		return false
	}
	return true
}
