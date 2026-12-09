package workspacefiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceOperations(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "work")
	other := t.TempDir()
	putFile(t, filepath.Join(cwd, "notes", "text.txt"), "first\r\nsecond \u4e2d\r\nthird")
	putFile(t, filepath.Join(cwd, "README.txt"), "readme")
	putFile(t, filepath.Join(cwd, "image.bin"), "\x00\xff")
	putFile(t, filepath.Join(other, "authorized.txt"), "other authorized root")
	workspace := openTestWorkspace(t, cwd, root, other)

	got := execute(t, workspace, OpListDirectory, Input{})
	wantEntries := []Entry{
		{Path: "README.txt", Name: "README.txt", Type: "file", Size: 6},
		{Path: "image.bin", Name: "image.bin", Type: "file", Size: 2},
		{Path: "notes", Name: "notes", Type: "directory"},
	}
	if got.Path != "." || got.Truncated || !reflect.DeepEqual(got.Entries, wantEntries) {
		t.Fatalf("list_directory = %+v, want entries %+v", got, wantEntries)
	}
	got = execute(t, workspace, OpListFiles, Input{Pattern: "*.txt"})
	if len(got.Entries) != 2 || got.Entries[1].Path != "notes/text.txt" || got.Truncated {
		t.Fatalf("list_files = %+v", got)
	}
	got = execute(t, workspace, OpListFiles, Input{Pattern: "notes/*.txt"})
	if len(got.Entries) != 1 || got.Entries[0].Path != "notes/text.txt" {
		t.Fatalf("list_files with relative pattern = %+v", got)
	}
	got = execute(t, workspace, OpListFiles, Input{Pattern: "other*"})
	if got.Entries == nil || len(got.Entries) != 0 {
		t.Fatalf("empty result = %+v", got)
	}
	got = execute(t, workspace, OpReadFile, Input{Path: "notes/text.txt", StartLine: 2, EndLine: 2})
	if got.Content != "second \u4e2d\r\n" || got.StartLine != 2 || got.EndLine != 2 {
		t.Fatalf("bounded line read = %+v", got)
	}
	got = execute(t, workspace, OpReadFile, Input{Path: "notes/text.txt", StartLine: 3})
	if got.Content != "third" || got.StartLine != 3 || got.EndLine != 3 {
		t.Fatalf("open-ended read = %+v", got)
	}
	got = execute(t, workspace, OpReadFile, Input{Path: "notes/text.txt", StartLine: 4})
	if got.Content != "" || got.StartLine != 0 || got.EndLine != 0 {
		t.Fatalf("read beyond EOF = %+v", got)
	}
	abs := filepath.Join(other, "authorized.txt")
	got = execute(t, workspace, OpReadFile, Input{Path: abs})
	if got.Path != filepath.ToSlash(abs) || got.Content != "other authorized root" {
		t.Fatalf("absolute read = %+v", got)
	}
	got = execute(t, workspace, OpListDirectory, Input{Path: other})
	if len(got.Entries) != 1 || got.Entries[0].Path != filepath.ToSlash(abs) {
		t.Fatalf("absolute list = %+v", got)
	}

	created := Input{Path: "new.txt", Content: "new content", Mode: ModeCreate}
	got = execute(t, workspace, OpWriteFile, created)
	if got.BytesWritten != len(created.Content) {
		t.Fatalf("write_file = %+v", got)
	}
	created.Content = "must not replace"
	checkFailure(t, workspace, OpWriteFile, created, CodeAlreadyExists)
	checkDisk(t, filepath.Join(cwd, created.Path), "new content")
	checkFailure(t, workspace, OpWriteFile, Input{Path: "missing.txt", Mode: ModeUpdate}, CodeNotFound)
	if _, err := os.Stat(filepath.Join(cwd, "missing.txt")); !os.IsNotExist(err) {
		t.Fatalf("update created missing file: %v", err)
	}
	execute(t, workspace, OpWriteFile, Input{Path: created.Path, Mode: ModeUpdate, Content: "short"})
	checkDisk(t, filepath.Join(cwd, created.Path), "short")
	execute(t, workspace, OpWriteFile, Input{Path: created.Path, Mode: ModeUpdate})
	checkDisk(t, filepath.Join(cwd, created.Path), "")
	checkTextResult := execute(t, workspace, OpReadFile, Input{Path: created.Path})
	if checkTextResult.Content != "" || checkTextResult.StartLine != 0 || checkTextResult.EndLine != 0 {
		t.Fatalf("empty read = %+v", checkTextResult)
	}
}

func TestWorkspaceValidation(t *testing.T) {
	root := t.TempDir()
	outside := root + "-outside"
	putFile(t, filepath.Join(root, "binary"), "ab\x00cd")
	putFile(t, filepath.Join(root, "invalid-utf8"), "\xff")
	putFile(t, filepath.Join(root, "large"), strings.Repeat("a", MaxTextBytes+1))
	workspace := openTestWorkspace(t, root, root)

	for _, test := range []struct {
		name, operation, code string
		input                 Input
	}{
		{"operation", "unknown", CodeInvalidOperation, Input{}},
		{"absolute outside", OpReadFile, CodeOutsideRoot, Input{Path: filepath.Join(outside, "missing")}},
		{"parent path", OpReadFile, CodeInvalidPath, Input{Path: filepath.Join("..", "missing")}},
		{"empty path", OpReadFile, CodeInvalidPath, Input{}},
		{"directory as file", OpReadFile, CodeNotRegularFile, Input{Path: "."}},
		{"file as directory", OpListDirectory, CodeNotDirectory, Input{Path: "binary"}},
		{"invalid pattern", OpListFiles, CodeInvalidInput, Input{Pattern: "["}},
		{"invalid range", OpReadFile, CodeInvalidInput, Input{Path: "binary", StartLine: 3, EndLine: 2}},
		{"binary read", OpReadFile, CodeNotText, Input{Path: "binary"}},
		{"binary update", OpWriteFile, CodeNotText, Input{Path: "binary", Mode: ModeUpdate, Content: "text"}},
		{"UTF-8 read", OpReadFile, CodeNotText, Input{Path: "invalid-utf8"}},
		{"UTF-8 write", OpWriteFile, CodeNotText, Input{Path: "new", Content: "\xff", Mode: ModeCreate}},
		{"large read", OpReadFile, CodeTooLarge, Input{Path: "large", EndLine: 1}},
		{"large write", OpWriteFile, CodeTooLarge, Input{Path: "new", Content: strings.Repeat("x", MaxTextBytes+1), Mode: ModeCreate}},
		{"implicit write mode", OpWriteFile, CodeInvalidInput, Input{Path: "new"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkFailure(t, workspace, test.operation, test.input, test.code)
		})
	}
	checkDisk(t, filepath.Join(root, "binary"), "ab\x00cd")
	if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatalf("invalid write created a file: %v", err)
	}
	_, err := Open(root)
	assertCode(t, err, CodeInvalidInput)
	_, err = Open(outside, root)
	assertCode(t, err, CodeOutsideRoot)
	_, err = Open(root, ".")
	assertCode(t, err, CodeInvalidPath)
	_, err = Open(filepath.Join(root, "missing"), root)
	assertCode(t, err, CodeNotFound)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = workspace.Execute(ctx, OpListDirectory, Input{})
	assertCode(t, err, CodeCanceled)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled error lost its context cause: %v", err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	checkFailure(t, workspace, OpListDirectory, Input{}, CodeClosed)
}

func TestWorkspaceListingBounds(t *testing.T) {
	root := t.TempDir()
	for index := range MaxListEntries + 1 {
		putFile(t, filepath.Join(root, fmt.Sprintf("%04d.txt", index)), "")
	}
	workspace := openTestWorkspace(t, root, root)
	for _, operation := range []string{OpListDirectory, OpListFiles} {
		got := execute(t, workspace, operation, Input{})
		if len(got.Entries) != MaxListEntries || !got.Truncated {
			t.Fatalf("%s returned %d entries, truncated = %t", operation, len(got.Entries), got.Truncated)
		}
	}
	if err := os.Remove(filepath.Join(root, "0200.txt")); err != nil {
		t.Fatal(err)
	}
	got := execute(t, workspace, OpListFiles, Input{})
	if len(got.Entries) != MaxListEntries || got.Truncated {
		t.Fatalf("list at exact limit returned %d entries, truncated = %t", len(got.Entries), got.Truncated)
	}
	deepFile := filepath.Join(root, strings.Repeat("d"+string(filepath.Separator), maxListDepth+1), "deep.txt")
	putFile(t, deepFile, "")
	got = execute(t, workspace, OpListFiles, Input{Pattern: "deep.txt"})
	if len(got.Entries) != 0 || !got.Truncated {
		t.Fatalf("list at depth limit = %+v", got)
	}
}

func TestWorkspaceDoesNotFollowDirectoryLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	putFile(t, filepath.Join(outside, "note.txt"), "unmodified")
	if err := os.Symlink(outside, filepath.Join(root, "shortcut")); err != nil {
		t.Skipf("temporary filesystem does not permit directory symlinks: %v", err)
	}
	workspace := openTestWorkspace(t, root, root)
	checkFailure(t, workspace, OpListDirectory, Input{Path: "shortcut"}, CodeUnsafeFile)
	checkFailure(t, workspace, OpReadFile, Input{Path: "shortcut/note.txt"}, CodeUnsafeFile)
	checkFailure(t, workspace, OpWriteFile, Input{Path: "shortcut/note.txt", Mode: ModeUpdate}, CodeUnsafeFile)
	got := execute(t, workspace, OpListFiles, Input{})
	if len(got.Entries) != 0 || got.Truncated {
		t.Fatalf("list includes a directory link: %+v", got)
	}
	checkDisk(t, filepath.Join(outside, "note.txt"), "unmodified")
}

func TestWorkspaceJSON(t *testing.T) {
	var input Input
	if err := json.Unmarshal([]byte(`{"path":"a","pattern":"*.txt","start_line":2,"end_line":3,"content":"text","mode":"create"}`), &input); err != nil {
		t.Fatal(err)
	}
	if input != (Input{Path: "a", Pattern: "*.txt", StartLine: 2, EndLine: 3, Content: "text", Mode: ModeCreate}) {
		t.Fatalf("decoded input = %+v", input)
	}
	result := Result{Path: ".", Entries: []Entry{}, Truncated: true}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"entries":[],"truncated":true`) {
		t.Fatalf("encoded result = %s", encoded)
	}
}

func openTestWorkspace(t *testing.T, cwd string, roots ...string) *Workspace {
	t.Helper()
	if !supportedPlatform {
		t.Skip("workspace filesystem unavailable")
	}
	workspace, err := Open(cwd, roots...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := workspace.Close(); err != nil {
			t.Error(err)
		}
	})
	return workspace
}

func putFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkDisk(t *testing.T, name, want string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || string(data) != want {
		t.Fatalf("on-disk content = %q, %v; want %q", data, err, want)
	}
}

func execute(t *testing.T, workspace *Workspace, operation string, input Input) Result {
	t.Helper()
	result, err := workspace.Execute(t.Context(), operation, input)
	if err != nil {
		t.Fatalf("%s %q: %v", operation, input.Path, err)
	}
	return result
}

func checkFailure(t *testing.T, workspace *Workspace, operation string, input Input, code string) {
	t.Helper()
	_, err := workspace.Execute(t.Context(), operation, input)
	assertCode(t, err, code)
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("error = %#v, want code %q", err, code)
	}
}
