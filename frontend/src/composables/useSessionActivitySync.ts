import { onScopeDispose } from 'vue'
import { realtime } from '@/realtime/dispatcher'
import { useSessionActivityStore } from '@/stores/sessionActivity'
import {
  SessionRunStateSchema,
  SessionRunStatus,
  type SessionRunState,
} from '@/gen/weknora/session/v1/session_pb'

/** 在当前工作空间的作用域内同步会话运行标记，离开时注销监听。 */
export function useSessionActivitySync() {
  const activity = useSessionActivityStore()

  function onRunState(state: SessionRunState) {
    const { sessionId, assistantMessageId, status } = state

    if (!sessionId || !assistantMessageId) return

    const current = activity.entries[sessionId]

    switch (status) {
      case SessionRunStatus.RUNNING:
        if (current?.messageId === assistantMessageId) return

        // 本地正在提交问题，尚未收到助手消息 ID。
        if (current && !current.detached && !current.messageId) return

        activity.update(sessionId, true, assistantMessageId, true)
        break

      case SessionRunStatus.COMPLETED:
      case SessionRunStatus.CANCELLED:
      case SessionRunStatus.FAILED:
      case SessionRunStatus.AWAITING_INPUT:
        activity.update(sessionId, false, assistantMessageId)
        break
    }
  }

  onScopeDispose(realtime.on(SessionRunStateSchema, onRunState))
  // 重连后立即核对离开过的会话，已接流的轮次由聊天页负责。
  onScopeDispose(realtime.onReady(() => activity.refresh()))
}
