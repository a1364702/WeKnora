package cmd

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
)

func TestSkillPackageCommands(t *testing.T) {
	const base = "/" + "api/v1/skill-packages"
	const pack = `{"id":"pkg","name":"reporting","version":"1.0","description":"Reports","revision":0,"updated_at":"2026-12-07T08:00:00Z","references":[{"knowledge_base_id":"kb","knowledge_base_name":"Guide","source":"direct"}]}`
	const skill = "---\nname: reporting\ndescription: Reports\n---\n"
	local := t.TempDir()
	skillPath := filepath.Join(local, "SKILL.md")
	require.NoError(t, os.WriteFile(skillPath, []byte(skill), 0o600))
	zipPath := filepath.Join(local, "reporting.zip")
	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	entry, err := zipWriter.Create("SKILL.md")
	require.NoError(t, err)
	_, err = io.WriteString(entry, skill)
	require.NoError(t, err)
	require.NoError(t, zipWriter.Close())
	require.NoError(t, os.WriteFile(zipPath, archive.Bytes(), 0o600))
	exportPath := filepath.Join(local, "exported.zip")

	tests := []struct {
		name   string
		args   []string
		method string
		path   string
		query  map[string]string
		body   string
		result string
	}{
		{name: "list", args: []string{"list", "--query", "docs + notes"}, method: "GET", path: base, query: map[string]string{"q": "docs + notes"}, result: `[` + pack + `]`},
		{name: "view", args: []string{"view", "pkg"}, method: "GET", path: base + "/pkg", result: pack},
		{name: "files", args: []string{"files", "pkg"}, method: "GET", path: base + "/pkg/files", result: `[]`},
		{name: "read", args: []string{"read", "pkg", "docs/a & b.md"}, method: "GET", path: base + "/pkg/file", query: map[string]string{"path": "docs/a & b.md"}, result: `{"path":"docs/a & b.md","size":2,"encoding":"utf-8","content":"ok"}`},
		{name: "create", args: []string{"create", "--file", "SKILL.md=" + skillPath}, method: "POST", path: base + "/files", body: `{"files":{"SKILL.md":"---\nname: reporting\ndescription: Reports\n---\n"}}`, result: pack},
		{name: "update", args: []string{"update", "pkg", "--revision", "0", "--file", "SKILL.md=" + skillPath, "--delete-file", "old.md", "-y"}, method: "PATCH", path: base + "/pkg", body: `{"revision":0,"files":{"SKILL.md":"---\nname: reporting\ndescription: Reports\n---\n"},"delete_files":["old.md"]}`, result: pack},
		{name: "import", args: []string{"import", zipPath}, method: "POST", path: base, result: pack},
		{name: "replace", args: []string{"import", zipPath, "--replace-id", "pkg", "-y"}, method: "POST", path: base, result: pack},
		{name: "export", args: []string{"export", "pkg", "--output", exportPath}, method: "GET", path: base + "/pkg/download"},
		{name: "export-stdout", args: []string{"export", "pkg", "--output", "-"}, method: "GET", path: base + "/pkg/download"},
		{name: "delete", args: []string{"delete", "pkg", "-y"}, method: "DELETE", path: base + "/pkg", result: `{"id":"pkg","deleted":true}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, stderr := iostreams.SetForTest(t)
			calls := make(chan struct{}, 2)
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls <- struct{}{}
				assert.Equal(t, "Bearer test-token", request.Header.Get("Authorization"))
				assert.Empty(t, request.Header.Get("X-Tenant-ID"))
				assert.Equal(t, test.method, request.Method)
				assert.Equal(t, test.path, request.URL.Path)
				assert.Len(t, request.URL.Query(), len(test.query))
				for key, value := range test.query {
					assert.Equal(t, value, request.URL.Query().Get(key))
				}
				if test.body != "" {
					content, err := io.ReadAll(request.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, test.body, string(content))
				}
				if test.name == "import" || test.name == "replace" {
					file, header, err := request.FormFile("file")
					if !assert.NoError(t, err) {
						writer.WriteHeader(http.StatusBadRequest)
						return
					}
					defer file.Close()
					assert.Equal(t, "reporting.zip", header.Filename)
					content, err := io.ReadAll(file)
					assert.NoError(t, err)
					assert.Equal(t, archive.Bytes(), content)
					if test.name == "replace" {
						assert.Equal(t, "pkg", request.FormValue("replace_id"))
					} else {
						assert.NotContains(t, request.Form, "replace_id")
					}
				}
				switch test.name {
				case "export", "export-stdout":
					writer.Header().Set("Content-Type", "application/zip")
					_, _ = writer.Write(archive.Bytes())
				case "delete":
					writer.WriteHeader(http.StatusNoContent)
				default:
					fmt.Fprintf(writer, `{"success":true,"data":%s}`, test.result)
				}
			}))
			defer server.Close()
			t.Setenv("WEKNORA_HOST", server.URL)
			t.Setenv("WEKNORA_TOKEN", "test-token")
			t.Setenv("XDG_CONFIG_HOME", local)
			root := NewRootCmd(cmdutil.New())
			root.SetArgs(append([]string{"skill-package", "--format", "json"}, test.args...))
			require.NoError(t, root.Execute())
			assert.Len(t, calls, 1)
			assert.Empty(t, stderr.String())
			if test.name == "export-stdout" {
				assert.Equal(t, archive.Bytes(), out.Bytes())
				return
			}
			var envelope struct {
				OK   bool            `json:"ok"`
				Data json.RawMessage `json:"data"`
				Meta struct {
					Count *int `json:"count"`
				} `json:"meta"`
			}
			require.NoError(t, json.Unmarshal(out.Bytes(), &envelope))
			assert.True(t, envelope.OK)
			if test.name == "export" {
				contents, err := os.ReadFile(exportPath)
				require.NoError(t, err)
				assert.Equal(t, archive.Bytes(), contents)
				var result map[string]any
				require.NoError(t, json.Unmarshal(envelope.Data, &result))
				assert.Equal(t, exportPath, result["path"])
				assert.EqualValues(t, len(contents), result["bytes"])
				return
			}
			assert.JSONEq(t, test.result, string(envelope.Data))
			if test.name == "list" || test.name == "files" {
				require.NotNil(t, envelope.Meta.Count)
				assert.Equal(t, map[string]int{"list": 1, "files": 0}[test.name], *envelope.Meta.Count)
			}
		})
	}
}

func TestSkillPackageDryRunAndConfirmation(t *testing.T) {
	tests := []struct {
		action      string
		args        []string
		destructive bool
	}{
		{action: "create", args: []string{"create", "--file", "SKILL.md=nonexistent.md"}},
		{action: "update", args: []string{"update", "pkg", "--revision", "0", "--delete-file", "old.md"}, destructive: true},
		{action: "import", args: []string{"import", "nonexistent.zip"}},
		{action: "replace", args: []string{"import", "nonexistent.zip", "--replace-id", "pkg"}, destructive: true},
		{action: "delete", args: []string{"delete", "pkg"}, destructive: true},
		{action: "export", args: []string{"export", "pkg", "--output", filepath.Join(t.TempDir(), "missing.zip")}},
	}
	for _, test := range tests {
		t.Run(test.action, func(t *testing.T) {
			out, stderr := iostreams.SetForTest(t)
			factory := cmdutil.New()
			factory.Client = nil
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			root := NewRootCmd(factory)
			baseArgs := append([]string{"skill-package", "--format", "json"}, test.args...)
			root.SetArgs(append(append([]string(nil), baseArgs...), "--dry-run"))
			require.NoError(t, root.Execute())
			assert.Contains(t, out.String(), `"dry_run":true`)
			assert.Contains(t, out.String(), `"action":"skill-package.`+test.action+`"`)
			assert.NotContains(t, out.String(), `"data":`)
			assert.Empty(t, stderr.String())
			if test.action == "export" {
				_, err := os.Stat(test.args[len(test.args)-1])
				assert.ErrorIs(t, err, os.ErrNotExist)
			}
			if test.destructive {
				out.Reset()
				root = NewRootCmd(factory)
				root.SetArgs(baseArgs)
				err := root.Execute()
				var typed *cmdutil.Error
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, 10, cmdutil.ExitCode(err))
				require.NotNil(t, typed.Risk)
				assert.Equal(t, "skill-package."+test.action, typed.Risk.Action)
				assert.Contains(t, typed.RetryArgv, "-y")
				assert.Empty(t, out.String())
			}
		})
	}
}
