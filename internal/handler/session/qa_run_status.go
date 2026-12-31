package session

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// 发起端 SSE 和后台观察器都可能读到同一条停止标记。只有首次领取者可以收尾。
func (s *sseStreamContext) claimEnd(status sessionv1.SessionRunStatus) bool {
	s.endMu.Lock()
	defer s.endMu.Unlock()

	if s.endStatus != 0 {
		return false
	}
	s.endStatus = status
	return true
}

// Agent 退出时才能保存完整步骤。只认可显式停止，不能把掉线或运行租约失效当作用户取消。
func (h *Handler) finishAgentTurn(ctx context.Context, req *qaRequestContext, s *sseStreamContext, serviceErr error) {
	if s.checkStop != nil {
		s.checkStop()
	}

	status := sessionv1.SessionRunStatus_SESSION_RUN_STATUS_COMPLETED
	if serviceErr != nil || s.asyncCtx.Err() != nil {
		status = sessionv1.SessionRunStatus_SESSION_RUN_STATUS_FAILED
	}
	s.claimEnd(status)
	stopped := s.endStatus == sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED
	if stopped || s.asyncCtx.Err() != nil {
		injected := map[string]struct{}{}
		if s.steerSink != nil {
			injected = s.steerSink.InjectedIDs()
		}
		h.discardSteerBacklog(ctx, req.sessionID, s.assistantMessage.ID, injected)
		if stopped {
			h.saveStoppedReply(ctx, s, qaModeAgent)
			return
		}
		h.completeStreamAssistantMessage(ctx, s, req.query, req.userMessageID)
		return
	}

	// 写入完成标记前优先交接追加的提问；写入期间若才到达，再补领一次。
	kicked := h.kickNextRunFromSteerBacklog(ctx, req, s)
	h.completeStreamAssistantMessage(ctx, s, req.query, req.userMessageID)
	if !kicked {
		h.kickNextRunFromSteerBacklog(ctx, req, s)
	}
}

func (h *Handler) setupStopEventHandler(s *sseStreamContext, mode qaMode) {
	s.eventBus.On(event.EventStop, func(ctx context.Context, evt event.Event) error {
		stop, ok := evt.Data.(event.StopData)
		if !ok || stop.SessionID != s.session.ID || stop.MessageID != s.assistantMessage.ID {
			return nil
		}
		if !s.claimEnd(sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED) {
			return nil
		}

		s.cancel()
		if mode == qaModeNormal {
			// 快答通过后台事件输出；停止后不保证再收到最后一段正文。
			updateCtx := context.WithValue(context.WithoutCancel(ctx), types.TenantIDContextKey, s.session.TenantID)
			h.saveStoppedReply(updateCtx, s, qaModeNormal)
			if s.releaseTurn != nil {
				s.releaseTurn()
			}
		}
		return nil
	})
}

// 停止只保存已产生的内容，不触发后续建议、记忆、索引或额外的 SSE 完成帧。
func (h *Handler) saveStoppedReply(ctx context.Context, s *sseStreamContext, mode qaMode) {
	defer s.clearActiveTurn()
	message := s.streamHandler.stoppedReply(mode)
	if err := h.messageService.UpdateMessage(ctx, &message); err != nil {
		logger.Errorf(ctx, "保存已停止的回答 %s 失败：%v", message.ID, err)
		h.notifyRunState(ctx, s, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_FAILED)
		return
	}

	h.ackBackgroundNotices(ctx, &message)
	h.notifyRunState(ctx, s, sessionv1.SessionRunStatus_SESSION_RUN_STATUS_CANCELLED)
}

func (h *AgentStreamHandler) stoppedReply(mode qaMode) types.Message {
	h.mu.Lock()
	defer h.mu.Unlock()

	message := *h.assistantMessage
	// Agent 退出时正文可能还只保存在流处理器里；快答则仅保留领取停止前写入的正文。
	if mode == qaModeAgent && message.Content == "" {
		message.Content = h.finalAnswer
	}
	message.UpdatedAt = time.Now()
	message.RunState = ""
	message.IsCompleted = true
	return message
}

func (s *sseStreamContext) clearActiveTurn() {
	if s.clearActive != nil {
		s.clearActive()
	}
}

// 快答流可能在没有末帧时关闭。若停止回调已经领取收尾权，须等它写完消息再清理。
func (s *sseStreamContext) clearUnclaimedTurn() {
	s.endMu.Lock()
	defer s.endMu.Unlock()
	if s.endStatus == 0 {
		s.clearActiveTurn()
	}
}

func (h *Handler) notifyRunState(ctx context.Context, s *sseStreamContext, status sessionv1.SessionRunStatus) {
	if s.session == nil || h.sessionService == nil {
		return
	}

	// 当前版本只区分同一轮的开始与结束，跨轮次由助手消息 ID 定位。
	revision := int64(1)
	if status == sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING {
		revision = 0
	} else {
		s.clearActiveTurn()
	}
	clear := h.sessionService.NotifyRunStatusChanged(ctx, s.session, event.SessionRunEventData{
		UserMessageID:      s.userMessageID,
		AssistantMessageID: s.assistantMessage.ID,
		Status:             status,
		Revision:           revision,
	})
	if status == sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING {
		s.clearActive = clear
	}
}
