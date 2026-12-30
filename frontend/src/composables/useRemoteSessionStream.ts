import { computed, shallowRef, watch } from 'vue'
import type { SessionActivity } from '../stores/sessionActivityState'
import { isRequestCanceled } from '../utils/requestContext'
import type { ChatMessage } from './useChatStreamHandler'

interface RemoteSessionOptions {
  /** 当前可观察的网页会话，其他页面返回空字符串。 */
  sessionId: () => string
  /** 每次离开会话时递增，防止同一会话再次打开后接收旧请求。 */
  visit: () => number
  /** 侧栏与详情页共用的会话运行标记。 */
  entries: Record<string, SessionActivity>
  /** 历史加载、本地发问和其他流仍占用页面时暂缓接流。 */
  busy: () => boolean
  /** 只读最近一页，不移动历史分页游标。 */
  read: (sessionId: string) => Promise<ChatMessage[]>
  /** 查找该持久化 ID 对应的最后一个回答片段。 */
  findReply: (messageId: string) => ChatMessage | undefined
  /** 合并问题与回答，保留其他消息和草稿。 */
  merge: (rows: ChatMessage[]) => void
  /** 订阅已存在的助手消息，禁止重新提交问题。 */
  resume: (sessionId: string, messageId: string) => Promise<void>
}

/** 仅当前可见会话跟随其他端发起的回答，连接本身由页面的 useStream 管理。 */
export function useRemoteSessionStream(options: RemoteSessionOptions) {
  const pending = shallowRef<{ sessionId: string; messageId: string; visit: number }>()
  const detachedId = computed(() => {
    const entry = options.entries[options.sessionId()]
    return entry?.detached ? entry.messageId : ''
  })

  // 同一轮的开始和完成可能在一次渲染前到达。即使侧栏已消除标记，仍要读到最终消息。
  watch([options.sessionId, detachedId], ([sessionId, messageId], previous) => {
    if (sessionId !== previous[0]) pending.value = undefined
    if (sessionId && messageId) pending.value = { sessionId, messageId, visit: options.visit() }
  }, { immediate: true, flush: 'sync' })

  watch([pending, options.busy], ([turn, busy], _, onCleanup) => {
    if (!turn || busy) return
    const { sessionId, messageId, visit } = turn
    let cancelled = false
    onCleanup(() => { cancelled = true })

    function isCurrent() {
      return !cancelled && pending.value === turn && visit === options.visit()
        && sessionId === options.sessionId() && !options.busy()
    }

    return followTurn(sessionId, messageId, isCurrent).finally(() => {
      if (pending.value === turn && !cancelled) pending.value = undefined
    })
  }, { immediate: true })

  async function followTurn(sessionId: string, messageId: string, isCurrent: () => boolean) {
    if (!isCurrent() || options.findReply(messageId)?.is_completed) return

    try {
      let snapshot = selectTurn(await options.read(sessionId), messageId)
      if (!isCurrent()) return

      // 查询途中可能刚好落库；旧快照里的占位行不能当作最终回答。
      if (!detachedId.value && !snapshot?.settled) {
        snapshot = selectTurn(await options.read(sessionId), messageId)
        if (!isCurrent()) return
      }
      if (!snapshot || options.findReply(messageId)?.is_completed) return
      if (!snapshot.settled && detachedId.value !== messageId) return

      options.merge(snapshot.rows)
      if (snapshot.settled) return

      pending.value = undefined
      await options.resume(sessionId, messageId)
    } catch (error) {
      if (isCurrent() && !isRequestCanceled(error)) console.warn('读取远端会话回答失败', error)
    }
  }
}

// 一页可能还有旧的未完成回答。只认通知指定的持久化 ID，用 request_id 配对问题。
function selectTurn(rows: ChatMessage[], messageId: string) {
  const reply = rows.find(row => row.role === 'assistant' && row.id === messageId)
  if (!reply || reply.channel === 'im') return

  const questions = rows.filter(row => row.role === 'user' && reply.request_id && row.request_id === reply.request_id)
  const settled = Boolean(reply.is_completed) || reply.run_state === 'awaiting_input'
  return { rows: [...questions, reply], settled }
}
