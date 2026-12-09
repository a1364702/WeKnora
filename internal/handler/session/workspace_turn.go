package session

import (
	"context"
	stderrors "errors"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/desktopdevice"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/workspaceturn"
	"github.com/google/uuid"
)

const (
	maxWorkspaceQueryBytes   = 32 << 10
	maxWorkspaceHistoryBytes = 32 << 10
)

type workspaceExecution struct {
	kind     string
	deviceID string
}

type workspaceTurnRelay interface {
	EnqueueTurn(ctx context.Context, kind, deviceID string, job workspaceturn.Job) error
	WaitTurn(ctx context.Context, id string, emit func(workspaceturn.Update) error) error
	CancelTurn(ctx context.Context, id string)
}

func resolveWorkspaceExecution(ctx context.Context, session *types.Session, request *CreateKnowledgeQARequest) (*workspaceExecution, error) {
	kind, deviceID := request.ExecutionTarget, request.ExecutionDeviceID
	if request.LegacyDesktopDeviceID != "" && kind == "" {
		return nil, errors.NewBadRequestError("Update the client to use device execution. This message was not run.")
	}
	if kind == "" && deviceID == "" {
		kind, deviceID = session.ExecutionTarget, session.ExecutionDeviceID
	}
	if (kind == "" || kind == "ordinary") && deviceID == "" {
		return nil, nil
	}
	if kind != "local" && kind != "cloud" {
		return nil, errors.NewBadRequestError("invalid execution target")
	}
	principal, ok := types.PrincipalFromContext(ctx)
	_, dispatched := types.InternalDispatchFromContext(ctx)
	if session.Kind != "" || !ok || dispatched || principal.Type != types.PrincipalWebUser ||
		principal.ActingVia != "" || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return nil, errors.NewForbiddenError("device execution requires a signed-in user's personal conversation")
	}
	parsed, err := uuid.Parse(deviceID)
	if err != nil || parsed == uuid.Nil || parsed.String() != deviceID {
		return nil, errors.NewBadRequestError("Select an execution device. This message was not run.")
	}
	if len(request.Images)+len(request.AttachmentUploads)+len(request.AttachmentIDs) > 0 || request.LocalBrowserEnabled {
		return nil, errors.NewBadRequestError("Device execution currently accepts text messages only, without attachments or browser tools.")
	}
	if strings.TrimSpace(request.Query) == "" || len(request.Query) > maxWorkspaceQueryBytes {
		return nil, errors.NewBadRequestError("Device execution requires a non-empty message of at most 32 KiB.")
	}
	return &workspaceExecution{kind: kind, deviceID: deviceID}, nil
}

// executeWorkspaceQA 使用已有会话和流记录，推理、上下文组装和工具都留在目标设备。
func (h *Handler) executeWorkspaceQA(request *qaRequestContext) {
	ctx, sessionID := request.ctx, request.sessionID
	if h.workspaceTurns == nil {
		_ = request.c.Error(errors.NewServiceUnavailableError("Device execution is unavailable. This message was not run."))
		return
	}
	if err := h.rejectIfOtherAgentRunLive(ctx, request); err != nil {
		_ = request.c.Error(err)
		return
	}
	if err := h.rejectIfSessionRewinding(ctx, sessionID); err != nil {
		_ = request.c.Error(err)
		return
	}
	h.supersedeSuspendedRuns(ctx, sessionID)
	history, err := h.messageService.GetRecentMessagesBySession(ctx, sessionID, 24)
	if err != nil {
		_ = request.c.Error(errors.NewServiceUnavailableError("Could not load conversation history. This message was not run."))
		return
	}
	job := workspaceturn.Job{SessionID: sessionID, Query: request.query, History: workspaceHistory(history)}
	if request.session.ProjectID != nil {
		job.ProjectID = *request.session.ProjectID
	}
	request.assistantMessage = &types.Message{
		SessionID: sessionID, Role: "assistant", RequestID: request.requestID, Channel: request.channel,
		CreatedAt: time.Now(), ExecutionContext: types.MessageExecutionContext{WorkspaceTarget: request.workspace.kind},
	}
	if err := h.persistTurnMessages(ctx, request); err != nil {
		_ = request.c.Error(errors.NewInternalServerError("Could not save the conversation turn."))
		return
	}
	job.ID = request.assistantMessage.ID
	streamCtx := h.setupSSEStream(request, false, qaModeWorkspace)
	if streamCtx.liveRunFailed {
		streamCtx.cancel()
		h.rollbackTurnMessages(context.WithoutCancel(ctx), request, true, true)
		if stderrors.Is(streamCtx.liveRunErr, stream.ErrLiveRunExists) {
			_ = request.c.Error(errors.NewConflictError("another turn is already running in this session"))
		} else {
			_ = request.c.Error(errors.NewServiceUnavailableError("Failed to publish running turn"))
		}
		return
	}

	go h.relayWorkspaceTurn(streamCtx, *request.workspace, job)
	h.handleAgentEventsForSSE(ctx, request.c, sessionID, job.ID, request.requestID,
		streamCtx.eventBus, false, request.resourceRewriter)
}

func workspaceHistory(history []*types.Message) []workspaceturn.Message {
	var result []workspaceturn.Message
	remaining := maxWorkspaceHistoryBytes
	for _, message := range slices.Backward(history) {
		if message == nil || (message.Role != "user" && message.Role != "assistant") ||
			(message.Role == "assistant" && !message.IsCompleted) || message.Content == "" {
			continue
		}
		if len(message.Content) > remaining {
			break
		}
		result = append(result, workspaceturn.Message{Role: message.Role, Content: message.Content})
		remaining -= len(message.Content)
	}
	slices.Reverse(result)
	return result
}

func (h *Handler) relayWorkspaceTurn(streamCtx *sseStreamContext, target workspaceExecution, job workspaceturn.Job) {
	ctx := streamCtx.asyncCtx
	cleanup := context.WithoutCancel(ctx)
	defer streamCtx.cancel()
	defer func() {
		if err := h.streamManager.ClearLiveRun(cleanup, job.SessionID, job.ID); err != nil {
			logger.Warnf(cleanup, "workspace live run cleanup failed for session %s: %v", job.SessionID, err)
		}
	}()
	started := time.Now()
	msg := streamCtx.assistantMessage
	var failure string
	var receivedAnswer bool
	emit := func(kind event.EventType, data any) error {
		return streamCtx.eventBus.Emit(ctx, event.Event{Type: kind, SessionID: job.SessionID, Data: data})
	}
	if err := h.workspaceTurns.EnqueueTurn(ctx, target.kind, target.deviceID, job); err != nil {
		if stderrors.Is(err, desktopdevice.ErrExecutionOffline) {
			failure = "The selected device is not ready or is offline. This message did not run on that device."
		} else {
			failure = "The selected device could not accept this message. No other execution target was used."
		}
	} else {
		defer h.workspaceTurns.CancelTurn(cleanup, job.ID)
		err := h.workspaceTurns.WaitTurn(ctx, job.ID, func(update workspaceturn.Update) error {
			switch update.Kind {
			case workspaceturn.KindToolCall:
				return emit(event.EventAgentToolCall, event.AgentToolCallData{ToolCallID: update.CallID, ToolName: update.Tool})
			case workspaceturn.KindToolResult, workspaceturn.KindToolError:
				result := event.AgentToolResultData{ToolCallID: update.CallID, ToolName: update.Tool,
					Success: update.Kind == workspaceturn.KindToolResult}
				if result.Success {
					result.Output = update.Content
				} else {
					result.Error = "The file operation did not complete."
				}
				appendQuickAnswerToolCall(msg, types.ToolCall{ID: result.ToolCallID, Name: result.ToolName,
					Result: &types.ToolResult{Success: result.Success, Output: result.Output, Error: result.Error}})
				return emit(event.EventAgentToolResult, result)
			case workspaceturn.KindAnswer:
				msg.Content = update.Content
				receivedAnswer = true
				return emit(event.EventAgentFinalAnswer, event.AgentFinalAnswerData{Content: update.Content, Done: true})
			case workspaceturn.KindFailed:
				failure = "The selected device reported that this turn failed. No other execution target was used."
			}
			return nil
		})
		if stderrors.Is(err, desktopdevice.ErrExecutionUnclaimed) {
			failure = "The selected device did not receive this message. It did not run on that device."
		} else if !receivedAnswer && failure == "" {
			failure = "The selected device stopped responding before returning a reply. No other execution target was used."
		}
	}
	if failure != "" && ctx.Err() == nil {
		msg.Content = failure
	}
	msg.IsCompleted = true
	msg.UpdatedAt = time.Now()
	msg.AgentDurationMs = time.Since(started).Milliseconds()
	persistErr := h.messageService.UpdateMessage(cleanup, msg)
	if persistErr != nil {
		logger.Errorf(cleanup, "Failed to persist workspace turn %s: %v", job.ID, persistErr)
	}
	if ctx.Err() != nil {
		return
	}
	if persistErr != nil {
		_ = emit(event.EventError, event.ErrorData{Error: "Failed to save the device reply.", Stage: "message_persistence", SessionID: job.SessionID})
		return
	}
	if failure != "" {
		_ = emit(event.EventError, event.ErrorData{Error: failure, Stage: "workspace_execution", SessionID: job.SessionID})
	}
	_ = emit(event.EventAgentComplete, event.AgentCompleteData{MessageID: job.ID, TotalDurationMs: msg.AgentDurationMs})
	if err := streamCtx.streamHandler.publishCompletion(cleanup); err != nil {
		logger.Errorf(cleanup, "Failed to publish workspace turn completion %s: %v", job.ID, err)
	}
}
