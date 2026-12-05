package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/imaccount"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/personaltodo"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	ToolPersonalTodoList   = "personal_todo_list"
	ToolPersonalTodoGet    = "personal_todo_get"
	ToolPersonalTodoCreate = "personal_todo_create"
	ToolPersonalTodoUpdate = "personal_todo_update"
	ToolPersonalTodoDelete = "personal_todo_delete"
)

const todoFieldsSchema = `
  "title": {"type":"string","maxLength":250},
  "notes": {"type":"string","maxLength":8000,"description":"Empty string clears notes."},
  "due_date": {"type":"string","description":"Absolute date YYYY-MM-DD in the user's calendar, or an empty string to clear."},
  "remind_at": {"type":"string","description":"RFC3339 timestamp with explicit offset, or an empty string to clear."},
  "source_url": {"type":"string","description":"HTTP(S) or /platform/ link, or an empty string to clear."}`

type personalTodoService interface {
	List(context.Context, personaltodo.ListFilter) ([]personaltodo.Todo, error)
	Get(context.Context, string) (*personaltodo.Todo, error)
	Create(context.Context, personaltodo.CreateInput) (*personaltodo.Todo, error)
	Update(context.Context, string, personaltodo.UpdateInput) (*personaltodo.Todo, error)
	Delete(context.Context, string, int64) error
}

type personalTodoDeleteArgs struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

type personalTodoTool struct {
	BaseTool
	service personalTodoService
}

func PersonalTodoAllowed(ctx context.Context) bool {
	if imaccount.HasLinkedAccount(ctx) {
		binding := collaboration.FromContext(ctx)
		return types.PrincipalAuthSourceFromContext(ctx) == types.AuthSourceIM && types.ActingViaFromContext(ctx) == "" &&
			(binding == nil || binding.Child == nil)
	}
	identity, ok := OperationIdentityFromContext(ctx)
	if !ok || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb ||
		types.ActingViaFromContext(ctx) != "" {
		return false
	}
	if binding := collaboration.FromContext(ctx); binding != nil && binding.Child != nil {
		return false
	}
	tenantID, _ := types.TenantIDFromContext(ctx)
	userID, _ := types.UserIDFromContext(ctx)
	return tenantID == identity.TenantID && userID == identity.UserID
}

func NewPersonalTodoTools(service personalTodoService, access types.AssistantAccessLevel, gate approval.BuiltinApproval) []types.Tool {
	return newPersonalTodoTools(service, access, gate, false)
}

func NewIMTodoTools(service personalTodoService, access types.AssistantAccessLevel, canConfirm bool) []types.Tool {
	if !canConfirm {
		access = types.AssistantAccessReadOnly
	}
	return newPersonalTodoTools(service, access, nil, true)
}

func newPersonalTodoTools(service personalTodoService, access types.AssistantAccessLevel, gate approval.BuiltinApproval, viaIM bool) []types.Tool {
	makeTool := func(name, description, schema string) *personalTodoTool {
		return &personalTodoTool{BaseTool: NewBaseTool(name, description, json.RawMessage(schema)), service: service}
	}
	tools := []types.Tool{
		makeTool(ToolPersonalTodoList,
			"List the signed-in user's personal todos in this workspace. 'today' includes overdue pending tasks. "+
				"Supply the user's IANA timezone for today or upcoming; ask if unknown. With a timezone, returns local_now for resolving relative dates.",
			`{"type":"object","properties":{
  "view":{"type":"string","enum":["all","inbox","today","upcoming","completed"]},
  "timezone":{"type":"string","description":"IANA timezone provided by the user, e.g. Asia/Shanghai; never guess from language or server time."},
  "limit":{"type":"integer","minimum":1,"maximum":100},
  "offset":{"type":"integer","minimum":0}
},"additionalProperties":false}`),
		makeTool(ToolPersonalTodoGet, "Read a personal todo and its current revision using the ID from the user's list.",
			`{"type":"object","properties":{"id":{"type":"string","format":"uuid"}},"required":["id"],"additionalProperties":false}`),
	}
	if access == types.AssistantAccessReadOnly || (gate == nil && !viaIM) {
		return tools
	}
	protect := func(tool *personalTodoTool, risk operations.Risk) types.Tool {
		if viaIM {
			return tool
		}
		return &ConfirmedTool{inner: tool, risk: risk, access: operations.Access{Level: access}, gate: gate, always: true}
	}
	return append(tools,
		protect(makeTool(ToolPersonalTodoCreate,
			"Create one personal todo. Always asks the user to confirm. Use absolute dates; ask for the user's timezone or exact date/time if ambiguous. Do not retry a declined change.",
			`{"type":"object","properties":{`+todoFieldsSchema+`},"required":["title"],"additionalProperties":false}`), operations.RiskWrite),
		protect(makeTool(ToolPersonalTodoUpdate,
			"Edit, complete, or reopen one personal todo. Read it first for its revision. Send only fields the user wants changed. "+
				"Always asks the user to confirm; do not retry a declined change or guess an ambiguous date or time. "+
				"Changing the due date clears the prior reminder unless you provide a different one.",
			`{"type":"object","properties":{`+todoFieldsSchema+`,
  "id":{"type":"string","format":"uuid"},
  "revision":{"type":"integer","minimum":1},
  "status":{"type":"string","enum":["pending","completed"]}
},"required":["id","revision"],"additionalProperties":false}`), operations.RiskWrite),
		protect(makeTool(ToolPersonalTodoDelete,
			"Permanently delete one personal todo and cancel any pending reminder. Read the todo first for its revision. "+
				"Always asks the user to confirm; do not retry a declined deletion.",
			`{"type":"object","properties":{
  "id":{"type":"string","format":"uuid"},
  "revision":{"type":"integer","minimum":1}
},"required":["id","revision"],"additionalProperties":false}`), operations.RiskDestructive),
	)
}

func (tool *personalTodoTool) ApprovalDescription(ctx context.Context, args json.RawMessage) string {
	switch tool.Name() {
	case ToolPersonalTodoCreate:
		return "Create a personal todo"
	case ToolPersonalTodoDelete:
		var input personalTodoDeleteArgs
		if PersonalTodoAllowed(ctx) && decodeTodoArgs(args, &input) == nil && input.ID != "" && input.Revision > 0 {
			if todo, err := tool.service.Get(ctx, input.ID); err == nil && todo.Revision == input.Revision {
				return "Permanently delete a personal todo: " + todo.Title
			}
		}
		return "Permanently delete a personal todo"
	}
	return "Update a personal todo"
}

func (tool *personalTodoTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !PersonalTodoAllowed(ctx) {
		return operationFailure(personaltodo.ErrForbidden.Error()), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var output any
	var err error
	switch tool.Name() {
	case ToolPersonalTodoList:
		var input struct {
			View     string `json:"view"`
			Timezone string `json:"timezone"`
			Limit    int    `json:"limit"`
			Offset   int    `json:"offset"`
		}
		if err := decodeTodoArgs(args, &input); err != nil {
			return operationFailure(err.Error()), nil
		}
		if (input.View == "today" || input.View == "upcoming") && input.Timezone == "" {
			return operationFailure("Ask the user for their IANA timezone before listing today or upcoming todos."), nil
		}
		var localNow string
		if input.Timezone != "" {
			location, loadErr := time.LoadLocation(input.Timezone)
			if loadErr != nil || input.Timezone == "Local" {
				return operationFailure("Timezone must be the user's IANA timezone, not the server timezone."), nil
			}
			localNow = time.Now().In(location).Format(time.RFC3339)
		}
		if input.Limit == 0 {
			input.Limit = 20
		}
		var items []personaltodo.Todo
		items, err = tool.service.List(ctx, personaltodo.ListFilter{
			View: input.View, Timezone: input.Timezone, Limit: input.Limit, Offset: input.Offset,
		})
		if err == nil {
			type summary struct {
				ID       string     `json:"id"`
				Title    string     `json:"title"`
				DueDate  string     `json:"due_date"`
				RemindAt *time.Time `json:"remind_at"`
				Status   string     `json:"status"`
				Revision int64      `json:"revision"`
			}
			rows := make([]summary, 0, len(items))
			for _, item := range items {
				rows = append(rows, summary{ID: item.ID, Title: item.Title, DueDate: item.DueDate,
					RemindAt: item.RemindAt, Status: item.Status, Revision: item.Revision})
			}
			result := map[string]any{"todos": rows}
			if len(rows) == input.Limit {
				result["next_offset"] = input.Offset + len(rows)
			}
			if localNow != "" {
				result["local_now"] = localNow
				result["timezone"] = input.Timezone
			}
			output = result
		}
	case ToolPersonalTodoGet:
		var input struct {
			ID string `json:"id"`
		}
		if err := decodeTodoArgs(args, &input); err != nil {
			return operationFailure(err.Error()), nil
		}
		output, err = tool.service.Get(ctx, input.ID)
	case ToolPersonalTodoCreate:
		var fields personaltodo.Fields
		if err := decodeTodoArgs(args, &fields); err != nil {
			return operationFailure(err.Error()), nil
		}
		meta, ok := ToolExecFromContext(ctx)
		if !ok || meta.SessionID == "" || meta.AssistantMessageID == "" || meta.ToolCallID == "" {
			return operationFailure("Cannot safely create a todo without a conversation turn and tool call ID."), nil
		}
		call, _ := json.Marshal([3]string{meta.SessionID, meta.AssistantMessageID, meta.ToolCallID})
		key := fmt.Sprintf("assistant:%x", sha256.Sum256(call))
		output, err = tool.change(ctx, "新增待办", fields, func(ctx context.Context) (any, error) {
			return tool.service.Create(ctx, personaltodo.CreateInput{Fields: fields, IdempotencyKey: key})
		})
	case ToolPersonalTodoUpdate:
		var input struct {
			ID string `json:"id"`
			personaltodo.UpdateInput
		}
		if err := decodeTodoArgs(args, &input); err != nil {
			return operationFailure(err.Error()), nil
		}
		if input.ID == "" || input.Revision < 1 {
			return operationFailure("Read the todo first and supply its id and positive revision."), nil
		}
		if input.Fields == (personaltodo.Fields{}) && input.Status == nil {
			return operationFailure("Supply at least one field to update."), nil
		}
		summary, previewErr := tool.changeSummary(ctx, "修改待办", input.ID, input.Revision)
		if previewErr != nil {
			err = previewErr
			break
		}
		output, err = tool.change(ctx, summary, input.UpdateInput, func(ctx context.Context) (any, error) {
			return tool.service.Update(ctx, input.ID, input.UpdateInput)
		})
	case ToolPersonalTodoDelete:
		var input personalTodoDeleteArgs
		if err := decodeTodoArgs(args, &input); err != nil {
			return operationFailure(err.Error()), nil
		}
		if input.ID == "" || input.Revision < 1 {
			return operationFailure("Read the todo first and supply its id and positive revision."), nil
		}
		summary, previewErr := tool.changeSummary(ctx, "永久删除待办", input.ID, input.Revision)
		if previewErr != nil {
			err = previewErr
			break
		}
		output, err = tool.change(ctx, summary, nil, func(ctx context.Context) (any, error) {
			return map[string]any{"id": input.ID, "deleted": true}, tool.service.Delete(ctx, input.ID, input.Revision)
		})
	}
	if err != nil {
		var invalid personaltodo.InvalidInput
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.As(err, &invalid), errors.Is(err, personaltodo.ErrForbidden), errors.Is(err, personaltodo.ErrNotFound), errors.Is(err, personaltodo.ErrConflict), errors.Is(err, imaccount.ErrConfirmationBusy), errors.Is(err, imaccount.ErrForbidden):
			return operationFailure(err.Error()), nil
		default:
			logger.Warnf(ctx, "Personal todo tool %s failed: %v", tool.Name(), err)
			return operationFailure("Could not access personal todos."), nil
		}
	}
	data, err := json.Marshal(output)
	if err != nil {
		return nil, err
	}
	return &types.ToolResult{Success: true, Output: string(data)}, nil
}

func (tool *personalTodoTool) changeSummary(ctx context.Context, action, id string, revision int64) (string, error) {
	if !imaccount.HasLinkedAccount(ctx) {
		return action, nil
	}
	todo, err := tool.service.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if todo.Revision != revision {
		return "", personaltodo.ErrConflict
	}
	return action + " " + fmt.Sprintf("%q", todo.Title), nil
}

func (tool *personalTodoTool) change(ctx context.Context, summary string, fields any, apply func(context.Context) (any, error)) (any, error) {
	if !imaccount.HasLinkedAccount(ctx) {
		return apply(ctx)
	}
	if fields != nil {
		data, err := json.MarshalIndent(fields, "", "  ")
		if err != nil {
			return nil, err
		}
		summary += "\n" + string(data)
	}
	err := imaccount.StageChange(ctx, tool.Name(), summary, func(ctx context.Context) error {
		_, err := apply(ctx)
		return err
	})
	return map[string]string{"status": "awaiting_confirmation", "instruction": "The bot already sent the preview. Tell the user to confirm there; this change has NOT been applied."}, err
}

func decodeTodoArgs(args json.RawMessage, target any) error {
	args = bytes.TrimSpace(args)
	if len(args) == 0 || args[0] != '{' || !json.Valid(args) {
		return errors.New("arguments must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid personal todo arguments: %w", err)
	}
	return nil
}
