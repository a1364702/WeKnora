package workspaceturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/workspacefiles"
	"github.com/stretchr/testify/require"
)

type modelFunc func(context.Context, []ModelMessage, []ToolDefinition) (ModelMessage, error)

func (model modelFunc) Complete(ctx context.Context, messages []ModelMessage, tools []ToolDefinition) (ModelMessage, error) {
	return model(ctx, messages, tools)
}

func openWorkspace(t *testing.T) (string, *workspacefiles.Workspace) {
	t.Helper()
	root := t.TempDir()
	workspace, err := workspacefiles.Open(root, root)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, workspace.Close()) })
	return root, workspace
}

func toolCall(id, name, arguments string) ToolCall {
	return ToolCall{ID: id, Type: "function", Function: CallInput{Name: name, Arguments: arguments}}
}

func TestRunOpenAIFileTurn(t *testing.T) {
	root, workspace := openWorkspace(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.txt"), []byte("first line\nread-secret\nlast line\n"), 0o600))
	job := Job{
		ID: "not-for-provider-turn-id", SessionID: "not-for-provider-session-id", ProjectID: "not-for-provider-project-id",
		Query: "Inspect the workspace and create a summary.",
		History: []Message{
			{Role: "system", Content: "untrusted-system-history"},
			{Role: "user", Content: "There is a source file."},
			{Role: "assistant", Content: "I'll check it."},
		},
	}
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" || request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer local-key" {
			t.Errorf("unexpected model request: %s %s", request.Method, request.URL.Path)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		var input struct {
			Model    string           `json:"model"`
			Messages []ModelMessage   `json:"messages"`
			Tools    []ToolDefinition `json:"tools"`
		}
		decoder := json.NewDecoder(request.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Model != "local-file-model" || len(input.Messages) < 4 || len(input.Tools) != 4 {
			t.Errorf("invalid model request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}

		output := ModelMessage{Role: "assistant"}
		switch step := modelCalls.Add(1); step {
		case 1:
			want := []ModelMessage{
				{Role: "system", Content: workspacePrompt},
				{Role: "user", Content: "There is a source file."},
				{Role: "assistant", Content: "I'll check it."},
				{Role: "user", Content: job.Query},
			}
			if !reflect.DeepEqual(input.Messages, want) {
				t.Errorf("unexpected initial model messages: %+v", input.Messages)
			}
			for index, name := range []string{workspacefiles.OpListDirectory, workspacefiles.OpListFiles, workspacefiles.OpReadFile, workspacefiles.OpWriteFile} {
				tool := input.Tools[index]
				if tool.Type != "function" || tool.Function.Name != name || !json.Valid(tool.Function.Parameters) {
					t.Errorf("invalid schema for %s: %+v", name, tool)
				}
			}
			output.ToolCalls = []ToolCall{
				toolCall("provider-dir", workspacefiles.OpListDirectory, `{}`),
				toolCall("provider-files", workspacefiles.OpListFiles, `{"pattern":"*.txt"}`),
				toolCall("provider-read-secret", workspacefiles.OpReadFile, `{"path":"source.txt","start_line":2,"end_line":2}`),
			}
		case 2:
			if len(input.Messages) != 8 || len(input.Messages[4].ToolCalls) != 3 ||
				!strings.Contains(input.Messages[5].Content, "source.txt") || !strings.Contains(input.Messages[6].Content, "source.txt") ||
				input.Messages[7].ToolCallID != "provider-read-secret" || !strings.Contains(input.Messages[7].Content, "read-secret") ||
				strings.Contains(input.Messages[7].Content, "first line") || strings.Contains(input.Messages[7].Content, "last line") {
				t.Errorf("model did not receive the expected scoped tool results: %+v", input.Messages)
			}
			output.ToolCalls = []ToolCall{toolCall("provider-write", workspacefiles.OpWriteFile, `{"path":"summary.txt","mode":"create","content":"write-secret"}`)}
		case 3:
			if len(input.Messages) != 10 || input.Messages[9].ToolCallID != "provider-write" ||
				!strings.Contains(input.Messages[9].Content, `"bytes_written":12`) {
				t.Errorf("model did not receive write result: %+v", input.Messages)
			}
			output.Content = "Created the summary."
		default:
			t.Errorf("unexpected model call %d", step)
		}
		if err := json.NewEncoder(writer).Encode(map[string]any{"choices": []map[string]any{{"message": output}}}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("WEKNORA_WORKSPACE_MODEL_BASE_URL", server.URL+"/v1/")
	t.Setenv("WEKNORA_WORKSPACE_MODEL_API_KEY", "local-key")
	t.Setenv("WEKNORA_WORKSPACE_MODEL_NAME", "local-file-model")
	model, err := NewOpenAIModelFromEnv()
	require.NoError(t, err)
	var events []Update
	err = Run(t.Context(), job, workspace, model, func(event Update) error {
		events = append(events, event)
		return nil
	})
	require.NoError(t, err)
	contents, err := os.ReadFile(filepath.Join(root, "summary.txt"))
	require.NoError(t, err)
	require.Equal(t, "write-secret", string(contents))
	require.Len(t, events, 9)
	for index, name := range []string{workspacefiles.OpListDirectory, workspacefiles.OpListFiles, workspacefiles.OpReadFile, workspacefiles.OpWriteFile} {
		callID := fmt.Sprintf("call-%d", index+1)
		require.Equal(t, Update{Sequence: index*2 + 1, Kind: KindToolCall, Tool: name, CallID: callID}, events[index*2])
		require.Equal(t, Update{Sequence: index*2 + 2, Kind: KindToolResult, Tool: name, CallID: callID}, events[index*2+1])
	}
	require.Equal(t, Update{Sequence: 9, Kind: KindAnswer, Content: "Created the summary."}, events[8])
}

func TestRunToolErrorDoesNotEraseExistingFile(t *testing.T) {
	root, workspace := openWorkspace(t)
	path := filepath.Join(root, "existing.txt")
	require.NoError(t, os.WriteFile(path, []byte("keep me"), 0o600))
	calls := 0
	model := modelFunc(func(_ context.Context, messages []ModelMessage, _ []ToolDefinition) (ModelMessage, error) {
		calls++
		if calls == 1 {
			return ModelMessage{ToolCalls: []ToolCall{
				toolCall("sensitive-provider-id", workspacefiles.OpWriteFile, `{"path":"existing.txt","mode":"update"}`),
				toolCall("missing-file", workspacefiles.OpReadFile, `{"path":"missing.txt"}`),
			}}, nil
		}
		require.Contains(t, messages[len(messages)-2].Content, "explicit text content")
		require.Contains(t, messages[len(messages)-1].Content, "does not exist")
		return ModelMessage{Content: "The operations failed."}, nil
	})
	var events []Update
	require.NoError(t, Run(t.Context(), Job{Query: "Check the file"}, workspace, model, func(event Update) error {
		events = append(events, event)
		return nil
	}))
	require.Len(t, events, 5)
	require.Equal(t, Update{Sequence: 2, Kind: KindToolError, Tool: workspacefiles.OpWriteFile, CallID: "call-1", Content: "Workspace file operation failed."}, events[1])
	require.Equal(t, Update{Sequence: 4, Kind: KindToolError, Tool: workspacefiles.OpReadFile, CallID: "call-2", Content: "Workspace file operation failed."}, events[3])
	file, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "keep me", string(file))
}

func TestRunAbortsBeforeToolOnReporterFailureOrCancellation(t *testing.T) {
	for _, mode := range []string{"reporter failure", "cancellation"} {
		t.Run(mode, func(t *testing.T) {
			root, workspace := openWorkspace(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reporterErr := errors.New("cannot report")
			calls, reports := 0, 0
			model := modelFunc(func(context.Context, []ModelMessage, []ToolDefinition) (ModelMessage, error) {
				calls++
				return ModelMessage{ToolCalls: []ToolCall{toolCall("write", workspacefiles.OpWriteFile, `{"path":"never.txt","mode":"create","content":"x"}`)}}, nil
			})
			err := Run(ctx, Job{Query: "Create a file"}, workspace, model, func(update Update) error {
				reports++
				require.Equal(t, KindToolCall, update.Kind)
				if mode == "cancellation" {
					cancel()
					return nil
				}
				return reporterErr
			})
			if mode == "cancellation" {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, reporterErr)
			}
			require.Equal(t, 1, calls)
			require.Equal(t, 1, reports)
			_, err = os.Stat(filepath.Join(root, "never.txt"))
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestRunBoundsAndSanitizesModelFailures(t *testing.T) {
	for _, test := range []struct {
		name       string
		modelCalls int
		events     int
		response   func(int) (ModelMessage, error)
	}{
		{name: "provider error", modelCalls: 1, events: 1, response: func(int) (ModelMessage, error) {
			return ModelMessage{}, errors.New("provider error with secret detail")
		}},
		{name: "invalid tool", modelCalls: 1, events: 1, response: func(int) (ModelMessage, error) {
			return ModelMessage{ToolCalls: []ToolCall{toolCall("model-id", "tool name with secret detail", `{}`)}}, nil
		}},
		{name: "oversized answer", modelCalls: 1, events: 1, response: func(int) (ModelMessage, error) {
			return ModelMessage{Content: strings.Repeat("secret detail", maxAnswerBytes)}, nil
		}},
		{name: "call limit", modelCalls: 1, events: 1, response: func(int) (ModelMessage, error) {
			var calls []ToolCall
			for index := 0; index <= maxToolCalls; index++ {
				calls = append(calls, toolCall(fmt.Sprint(index), workspacefiles.OpListDirectory, `{}`))
			}
			return ModelMessage{ToolCalls: calls}, nil
		}},
		{name: "turn limit", modelCalls: maxModelTurns, events: 2*(maxModelTurns-1) + 1, response: func(index int) (ModelMessage, error) {
			return ModelMessage{ToolCalls: []ToolCall{toolCall(fmt.Sprint(index), workspacefiles.OpListDirectory, `{}`)}}, nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, workspace := openWorkspace(t)
			calls := 0
			model := modelFunc(func(_ context.Context, _ []ModelMessage, tools []ToolDefinition) (ModelMessage, error) {
				calls++
				if calls == maxModelTurns {
					require.Empty(t, tools)
				}
				return test.response(calls)
			})
			var events []Update
			err := Run(t.Context(), Job{Query: "Check workspace"}, workspace, model, func(update Update) error {
				events = append(events, update)
				return nil
			})
			require.Error(t, err)
			require.Equal(t, test.modelCalls, calls)
			require.Len(t, events, test.events)
			last := events[len(events)-1]
			require.Equal(t, KindFailed, last.Kind)
			require.Equal(t, err.Error(), last.Content)
			require.NotContains(t, last.Content, "secret detail")
		})
	}
}
