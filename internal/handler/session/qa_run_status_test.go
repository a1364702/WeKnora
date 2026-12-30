package session

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/event"
	sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
)

type runNotifications struct {
	stubSessionService                                // 沿用续流用例的会话归属判断。
	updates            chan event.SessionRunEventData // 按实际发布时间接收本轮状态。
}

func (s *runNotifications) NotifyRunStatusChanged(_ context.Context, _ *types.Session, data event.SessionRunEventData) {
	s.updates <- data
}

type stoppedMessages struct {
	imageCompletionMessages // 捕获写入时的正文和实际租户。
}

func (m *stoppedMessages) GetMessage(_ context.Context, sessionID, id string) (*types.Message, error) {
	return &types.Message{SessionID: sessionID, ID: id, Role: "assistant", RequestID: "req"}, nil
}

func newStopTurn(t *testing.T, mode qaMode) (*Handler, *sseStreamContext, *stoppedMessages, chan event.SessionRunEventData) {
	t.Helper()
	notices := &runNotifications{updates: make(chan event.SessionRunEventData, 8)}
	messages := &stoppedMessages{}
	h := &Handler{sessionService: notices, messageService: messages, streamManager: stream.NewMemoryStreamManager()}
	ctx := types.WithExecutionTenant(t.Context(), 1)
	s := h.setupSSEStream(&qaRequestContext{
		ctx: ctx, skipSSE: true, sessionID: "s", userMessageID: "u", requestID: "req",
		session:          &types.Session{ID: "s", TenantID: 1},
		assistantMessage: &types.Message{ID: "a", SessionID: "s", Role: "assistant"},
	}, false, mode)
	t.Cleanup(s.cancel)
	h.setupStopEventHandler(s, mode)
	if mode == qaModeNormal {
		h.registerQuickAnswerCompletionHandler(s, "s", "question", "u", 1)
		h.registerQuickAnswerFailureHandler(s, 1)
	}
	require.NoError(t, s.eventBus.Emit(ctx, event.Event{
		Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Content: "已有正文"},
	}))
	return h, s, messages, notices.updates
}

func requestStop(t *testing.T, h *Handler) {
	t.Helper()
	c, recorder := newTestGinContext(t, "")
	c.Set(types.TenantIDContextKey.String(), uint64(1))
	c.Params = gin.Params{{Key: "session_id", Value: "s"}}
	c.Request.Body = io.NopCloser(strings.NewReader(`{"message_id":"a"}`))
	h.StopSession(c)
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
}

func TestStopBeforeLastChunkWinsWithoutOriginalConnection(t *testing.T) {
	h, s, messages, updates := newStopTurn(t, qaModeNormal)
	requestStop(t, h)
	s.checkStop = h.startStopWatcher(s.asyncCtx, "s", "a", s.eventBus)

	// 最后一帧赶在后台观察器第一次轮询之前，仍应按先写入的 stop 收尾。
	require.NoError(t, s.eventBus.Emit(t.Context(), event.Event{
		Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Content: "迟到正文", Done: true},
	}))
	require.ErrorIs(t, s.asyncCtx.Err(), context.Canceled)
	require.Len(t, updates, 1)
	state := <-updates
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED, state.Status)
	require.Equal(t, "u", state.UserMessageID)
	require.Equal(t, "a", state.AssistantMessageID)
	require.Equal(t, "已有正文", messages.saved.Content)
	require.True(t, messages.saved.IsCompleted)

	c, recorder := newTestGinContext(t, "?message_id=a")
	c.Params = gin.Params{{Key: "session_id", Value: "s"}}
	h.ContinueStream(c)
	body := recorder.Body.String()
	require.Contains(t, body, "已有正文")
	require.Contains(t, body, `"response_type":"stop"`)
	require.NotContains(t, body, "迟到正文")
	require.NotContains(t, body, `"response_type":"complete"`)
}

func TestStopWatcherCancelsAgentAfterDisconnect(t *testing.T) {
	h, s, messages, updates := newStopTurn(t, qaModeAgent)
	s.checkStop = h.startStopWatcher(s.asyncCtx, "s", "a", s.eventBus)
	requestStop(t, h)
	select {
	case <-s.asyncCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("后台未收到停止请求")
	}
	require.Empty(t, updates, "Agent 退出并保存前不能通知取消完成")

	ctx := types.WithExecutionTenant(t.Context(), 1)
	h.finishAgentTurn(ctx, &qaRequestContext{sessionID: "s"}, s, context.Canceled)
	require.Equal(t, "已有正文", messages.saved.Content)
	require.True(t, messages.saved.IsCompleted)
	require.Len(t, updates, 1)
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED, (<-updates).Status)
}

func TestStopRacePersistsOnce(t *testing.T) {
	_, s, messages, updates := newStopTurn(t, qaModeNormal)
	stop := event.Event{Type: event.EventStop, Data: event.StopData{SessionID: "s", MessageID: "a"}}
	require.NoError(t, s.eventBus.Emit(t.Context(), event.Event{
		Type: event.EventStop, Data: event.StopData{SessionID: "s", MessageID: "old"},
	}))
	require.NoError(t, s.asyncCtx.Err())

	writes := 0
	messages.beforeSave = func() { writes++ }
	ctx := types.WithExecutionTenant(t.Context(), 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _ = s.eventBus.Emit(ctx, stop) })
	}
	wg.Wait()
	require.NoError(t, s.eventBus.Emit(ctx, event.Event{Type: event.EventError, Data: event.ErrorData{Error: "late"}}))
	require.Equal(t, 1, writes)
	require.Equal(t, uint64(1), messages.tenant)
	require.Len(t, updates, 1)
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED, (<-updates).Status)
}

func TestStopSaveFailureIsNotCancelled(t *testing.T) {
	_, s, messages, updates := newStopTurn(t, qaModeNormal)
	messages.err = errors.New("数据库不可用")
	require.NoError(t, s.eventBus.Emit(t.Context(), event.Event{
		Type: event.EventStop, Data: event.StopData{SessionID: "s", MessageID: "a"},
	}))
	require.Len(t, updates, 1)
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_FAILED, (<-updates).Status)
}

func TestStopAfterQuickAnswerEndDoesNotOverwriteStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string                     // 收尾来源。
		last   event.Event                // 先于停止到达的终止事件。
		status sessionv1.SessionRunStatus // 仅此状态可投递。
	}{
		{"completed", event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Done: true}},
			sessionv1.SessionRunStatus_SESSION_RUN_STATUS_COMPLETED},
		{"failed", event.Event{Type: event.EventError, Data: event.ErrorData{Error: "生成失败"}},
			sessionv1.SessionRunStatus_SESSION_RUN_STATUS_FAILED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s, messages, updates := newStopTurn(t, qaModeNormal)
			writes := 0
			messages.beforeSave = func() { writes++ }
			require.NoError(t, s.eventBus.Emit(t.Context(), tc.last))
			require.NoError(t, s.eventBus.Emit(t.Context(), event.Event{
				Type: event.EventStop, Data: event.StopData{SessionID: "s", MessageID: "a"},
			}))

			require.Equal(t, 1, writes)
			require.Len(t, updates, 1)
			require.Equal(t, tc.status, (<-updates).Status)
			require.NoError(t, s.asyncCtx.Err())
		})
	}
}
