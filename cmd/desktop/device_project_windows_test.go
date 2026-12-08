//go:build !bindings

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsProjectReadIsolation(t *testing.T) {
	base, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Windows 的默认临时目录在 AppData，不能作为项目授权目录。
	dir, err := os.MkdirTemp(base, "desktop-project-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	project := filepath.Join(dir, "project")
	outside := filepath.Join(dir, "outside")
	for _, folder := range []string{filepath.Join(project, "docs"), filepath.Join(project, "AppData"), filepath.Join(outside, "nested")} {
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		filepath.Join(project, "docs", "notes.txt"):    "项目文字\r\n",
		filepath.Join(project, "empty.txt"):            "",
		filepath.Join(project, "limit.txt"):            strings.Repeat("a", localProjectTextLimit),
		filepath.Join(project, "large.txt"):            strings.Repeat("a", localProjectTextLimit+1),
		filepath.Join(project, "binary.txt"):           "one\x00two",
		filepath.Join(project, "invalid.txt"):          "\xff",
		filepath.Join(project, "key.txt"):              "-----BEGIN PRIVATE KEY-----",
		filepath.Join(project, "AppData", "notes.txt"): "sensitive folder",
		filepath.Join(project, "credentials.txt"):      "sensitive file",
		filepath.Join(project, ".env"):                 "private environment",
		filepath.Join(outside, "outside.txt"):          "outside",
	} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(outside, "outside.txt"), filepath.Join(project, "hard.txt")); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"inside": filepath.Join(project, "docs"), "outside": outside} {
		if result, err := exec.Command("cmd.exe", "/c", "mklink", "/J", filepath.Join(project, link), target).CombinedOutput(); err != nil {
			t.Fatalf("创建测试联接失败：%v %s", err, result)
		}
	}
	read, closeRoot, err := openProjectReadRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRoot()
	if text, ok := read("docs/notes.txt"); !ok || text != "项目文字\r\n" {
		t.Fatal("无法通过固定句柄读取正常文本")
	}
	if text, ok := read("limit.txt"); !ok || len(text) != localProjectTextLimit {
		t.Fatal("未接受恰好 64 KiB 的文本")
	}
	if text, ok := read("empty.txt"); !ok || text != "" {
		t.Fatal("未接受空文本")
	}
	denied := []string{"../outside/outside.txt", "docs/../empty.txt", `C:/Windows/x.txt`, `docs\notes.txt`, "docs/notes.txt:stream", "docs/CON.txt", "docs/COM¹.txt", "/empty.txt", "empty.txt.", "docs", "hard.txt", "inside/notes.txt", "outside/outside.txt", "binary.txt", "invalid.txt", "large.txt", "key.txt", ".env", "AppData/notes.txt", "credentials.txt"}
	for _, name := range denied {
		if text, ok := read(name); ok || text != "" {
			t.Errorf("未拒绝 %q", name)
		}
	}
	for _, path := range []string{filepath.Join(project, "outside"), filepath.Join(project, "outside", "nested")} {
		if _, release, err := openProjectReadRoot(path); err == nil {
			release()
			t.Fatal("允许把联接或联接下的目录选为授权目录")
		}
	}
	if err := os.Symlink(filepath.Join(project, "empty.txt"), filepath.Join(project, "link.txt")); err == nil {
		if text, ok := read("link.txt"); ok || text != "" {
			t.Error("允许读取符号链接")
		}
	} else {
		t.Log("当前系统无符号链接创建权限，已实际覆盖目录联接")
	}
}
