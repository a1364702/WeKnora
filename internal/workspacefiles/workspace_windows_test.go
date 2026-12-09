package workspacefiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsTempWorkspace(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "Text.txt")
	putFile(t, file, "original\n")
	workspace := openTestWorkspace(t, root, root)

	got := execute(t, workspace, OpReadFile, Input{Path: strings.ToLower(file)})
	if got.Content != "original\n" {
		t.Fatalf("case-insensitive absolute read = %+v", got)
	}
	checkFailure(t, workspace, OpWriteFile, Input{Path: "TEXT.txt", Mode: ModeCreate, Content: "replacement"}, CodeAlreadyExists)
	checkDisk(t, file, "original\n")
	execute(t, workspace, OpWriteFile, Input{Path: file, Mode: ModeUpdate, Content: "ok"})
	checkDisk(t, file, "ok")

	for _, name := range []string{"NUL.txt", "COM1", "Text.txt:alternate", "Text.txt.", "Text.txt ", `\Text.txt`, `C:Text.txt`} {
		checkFailure(t, workspace, OpReadFile, Input{Path: name}, CodeInvalidPath)
	}
}

func TestWindowsHardLinkedFileIsRejected(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(t.TempDir(), "source.txt")
	putFile(t, source, "ordinary text")
	if err := os.Link(source, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("temporary filesystem does not support hard links: %v", err)
	}
	workspace := openTestWorkspace(t, root, root)
	checkFailure(t, workspace, OpReadFile, Input{Path: "link.txt"}, CodeUnsafeFile)
	checkFailure(t, workspace, OpWriteFile, Input{Path: "link.txt", Mode: ModeUpdate, Content: "changed"}, CodeUnsafeFile)
	checkDisk(t, source, "ordinary text")
}
