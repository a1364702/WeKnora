package session

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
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
	active             atomic.Bool                    // 仅观察这一次执行从登记到清理的区间。
}

func (s *runNotifications) NotifyRunStatusChanged(_ context.Context, _ *types.Session, data event.SessionRunEventData) func() {
	s.updates <- data
	if data.Status == sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING {
		s.active.Store(true)
		return func() { s.active.Store(false) }
	}
	return nil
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
	h.notifyRunState(ctx, s, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING)
	require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING, (<-notices.updates).Status)
	require.True(t, notices.active.Load())
	t.Cleanup(func() { require.False(t, notices.active.Load(), "收尾后仍有运行标记") })
	require.NoError(t, s.eventBus.Emit(ctx, event.Event{
		Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Content: "已有正文"},
	}))
	return h, s, messages, notices.updates
}

type activeTurnService struct {
	*runNotifications                                               // 观察真实 executeQA 的开始与收尾，省去模型依赖。
	quick             func(*types.QARequest, *event.EventBus) error // 快答可在返回后继续输出。
	potentialPause    *types.PromptSuspension                       // Agent 退出时的等待状态，空值表示正常完成。
}

func (*activeTurnService) UpdateSessionLastRequestState(context.Context, string, *types.SessionLastRequestState) error {
	return nil
}

func (s *activeTurnService) KnowledgeQA(_ context.Context, req *types.QARequest, bus *event.EventBus) error {
	return s.quick(req, bus)
}

func (s *activeTurnService) AgentQA(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
	return bus.Emit(ctx, event.Event{
		Type: event.EventAgentComplete,
		Data: event.AgentCompleteData{MessageID: req.AssistantMessageID, Suspended: s.potentialPause},
	})
}

func TestExecuteQAActiveTurn(t *testing.T) {
	for _, name := range []string{"快答末段", "快答无末段", "快答异常", "Agent 完成", "Agent 暂停", "Agent 移交"} {
		t.Run(name, func(t *testing.T) {
			svc := &activeTurnService{runNotifications: &runNotifications{updates: make(chan event.SessionRunEventData, 4)}}
			h := &Handler{sessionService: svc, messageService: &stoppedMessages{}, streamManager: stream.NewMemoryStreamManager()}
			req := &qaRequestContext{
				ctx: types.WithExecutionTenant(t.Context(), 1), skipSSE: true, sessionID: "s", userMessageID: "u",
				session:          &types.Session{ID: "s", TenantID: 1},
				assistantMessage: &types.Message{ID: "a", SessionID: "s", Role: "assistant"},
			}
			mode := qaModeNormal
			if strings.HasPrefix(name, "Agent") {
				mode = qaModeAgent
				if name != "Agent 完成" {
					svc.potentialPause = &types.PromptSuspension{PromptID: "p", Detached: name == "Agent 移交"}
				}
			}
			var exit func()
			var bus *event.EventBus
			svc.quick = func(request *types.QARequest, events *event.EventBus) error {
				if name == "快答异常" {
					panic("模型异常退出")
				}
				exit, bus = request.OnStreamExit, events
				return nil
			}
			h.executeQA(req, mode, false)
			require.Equal(t, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING, (<-svc.updates).Status)
			if mode == qaModeNormal && name != "快答异常" {
				require.True(t, svc.active.Load(), "服务返回时后台输出仍在进行")
				require.NotNil(t, exit)
				if name == "快答末段" {
					require.NoError(t, bus.Emit(req.ctx, event.Event{
						Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Done: true},
					}))
					require.False(t, svc.active.Load())
				}
				exit()
			}
			require.False(t, svc.active.Load())
		})
	}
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
