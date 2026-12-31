import { computed, onScopeDispose, shallowRef, watch } from 'vue'
import { realtime } from '../realtime/dispatcher'
import type { SessionActivity } from '../stores/sessionActivityState'
import { isRequestCanceled } from '../utils/requestContext'
import type { ChatMessage } from './useChatStreamHandler'
import { usePageRecovery } from './usePageRecovery'

interface MessagePage {
  /** 服务端按时间正序返回的原始消息，尚未展开本地展示片段。 */
  data: ChatMessage[]
  /** 最新页中可接续的网页回答；空串表示当前实例没有确认的活跃回答。 */
  active_assistant_message_id?: string
}

interface RemoteSessionOptions {
  /** 当前可观察的网页会话，其他页面返回空字符串。 */
  sessionId: () => string
  /** 每次离开会话时递增，防止同一会话再次打开后接收旧请求。 */
  visit: () => number
  /** 侧栏与详情页共用的会话运行标记。 */
  entries: Record<string, SessionActivity>
  /** 历史加载、本地发问和其他流仍占用页面时暂缓接流。 */
  busy: () => boolean
  /** 单轮跟随仅读最新页；重连时可继续读到原阅读位置。 */
  read: (sessionId: string, signal: AbortSignal, before?: string) => Promise<MessagePage>
  /** 仅普通网页会话启用历史核对。 */
  recoverable: () => boolean
  /** 读取历史时保留的最早时间，空串表示只需最新页。 */
  oldest: () => string
  /** 和历史查询共用的每页原始消息数。 */
  pageSize: () => number
  /** 校准历史和分页，保留未提交输入。 */
  replace: (rows: ChatMessage[], hasMore: boolean) => void
  /** 取消当前轮次的旧侧栏标记。 */
  settle: (sessionId: string, messageId: string) => void
  /** 查询确认已不能查看该会话时隐藏内容。 */
  unavailable: (sessionId: string) => void
  /** 查找该持久化 ID 对应的最后一个回答片段。 */
  findReply: (messageId: string) => ChatMessage | undefined
  /** 合并问题与回答，保留其他消息和草稿。 */
  merge: (rows: ChatMessage[]) => void
  /** 订阅已存在的助手消息，禁止重新提交问题。 */
  resume: (sessionId: string, messageId: string) => Promise<void>
}

/** 仅当前可见会话跟随其他端发起的回答，连接本身由页面的 useStream 管理。 */
export function useRemoteSessionStream(options: RemoteSessionOptions) {
  // 同一页面最多有一个待读目标，整页核对涵盖同时到达的单轮提示。
  const pending = shallowRef<{
    /** 登记时正在查看的会话。 */
    sessionId: string
    /** 重新进入同一会话也要作废旧目标。 */
    visit: number
    /** 通知指定的轮次，省略时重读历史。 */
    messageId?: string
    /** 本次只核对该轮的持久化结果，避免失败后反复接流。 */
    failedId?: string
  }>()
  let connection: AbortSignal | undefined
  let lastReadyAt = 0
  const detachedId = computed(() => {
    const entry = options.entries[options.sessionId()]
    return entry?.detached ? entry.messageId : ''
  })

  // 同一轮的开始和完成可能在一次渲染前到达。即使侧栏已消除标记，仍要读到最终消息。
  watch([options.sessionId, detachedId], ([sessionId, messageId], previous) => {
    if (sessionId !== previous[0]) pending.value = undefined
    if (pending.value && !pending.value.messageId && pending.value.visit === options.visit()) {
      pending.value = { ...pending.value }
      return
    }
    if (sessionId && messageId) pending.value = { sessionId, messageId, visit: options.visit() }
  }, { immediate: true, flush: 'sync' })

  function recover(failedId = '') {
    const sessionId = options.sessionId()
    if (!sessionId || !options.recoverable()) return
    pending.value = { sessionId, visit: options.visit(), failedId }
  }

  // 已连接时注册会同步回调，首屏已有历史查询。后续就绪才需要补齐离线缺口。
  let registering = true
  onScopeDispose(realtime.onReady(signal => {
    connection = signal
    if (!registering) {
      lastReadyAt = Date.now()
      recover()
    }
  }))
  registering = false
  usePageRecovery(() => {
    if (connection && !connection.aborted && Date.now() - lastReadyAt < 1_000) return
    recover()
  })

  // 整页回查与单轮跟随共用一个读取位置。查询中收到开始或结束时，作废旧结果再读。
  watch([pending, options.busy], async ([target, busy], _, onCleanup) => {
    if (!target || busy) return
    const { sessionId, visit, messageId, failedId } = target
    const controller = new AbortController()
    const signal = connection && !connection.aborted
      ? AbortSignal.any([controller.signal, connection]) : controller.signal
    onCleanup(() => controller.abort())

    function isCurrent() {
      return !signal.aborted && pending.value === target
        && visit === options.visit() && sessionId === options.sessionId() && !options.busy()
    }

    try {
      if (!isCurrent()) return
      if (messageId) await followTurn(sessionId, messageId, signal, isCurrent)
      else await restoreHistory(sessionId, signal, isCurrent, failedId)
    } catch (error) {
      if (!isCurrent() || isRequestCanceled(error)) return
      const response = error as { status?: number; $httpStatus?: number }
      const status = response?.$httpStatus ?? response?.status
      if (status === 401 || status === 403 || status === 404) options.unavailable(sessionId)
      else console.warn('读取远端会话回答失败', error)
    } finally {
      if (!controller.signal.aborted && !options.busy() && pending.value === target) pending.value = undefined
    }
  }, { immediate: true })

  async function restoreHistory(
    sessionId: string, signal: AbortSignal, isCurrent: () => boolean, failedId?: string, latest?: MessagePage,
  ) {
    const page = latest ?? await options.read(sessionId, signal)
    if (!isCurrent() || !Array.isArray(page.data)) return
    const oldest = options.oldest()
    const id = page.active_assistant_message_id
    const live = id && page.data.some(row => row.id === id && row.role === 'assistant'
      && row.channel !== 'im' && !row.is_completed && row.run_state !== 'awaiting_input')
    const rows = [...page.data]
    let more = rows.length >= options.pageSize()
    let cursor = String(rows[0]?.created_at || '')
    while (more && oldest && cursor !== oldest && Date.parse(cursor) >= Date.parse(oldest)) {
      const older = await options.read(sessionId, signal, cursor)
      if (!isCurrent() || !Array.isArray(older.data)) return
      const next = String(older.data[0]?.created_at || '')
      if (next && (next === cursor || Date.parse(next) > Date.parse(cursor))) return
      rows.unshift(...older.data)
      more = older.data.length >= options.pageSize()
      cursor = next
    }
    if (!isCurrent() || !options.recoverable()) return

    pending.value = undefined
    options.replace(rows, more)
    const entry = options.entries[sessionId]
    if (entry?.detached && (!live || entry.messageId !== id)) options.settle(sessionId, entry.messageId)
    // 续流失败只补读落库结果，不能立即循环接入同一条已失效的流。
    if (id && live && id !== failedId) await options.resume(sessionId, id)
  }

  async function followTurn(sessionId: string, messageId: string, signal: AbortSignal, isCurrent: () => boolean) {
    if (!isCurrent() || options.findReply(messageId)?.is_completed) return

    const page = await options.read(sessionId, signal)
    if (!isCurrent()) return
    let snapshot = selectTurn(page.data, messageId)
    // 休眠前留下的标记可能指向前一轮，不能用旧 ID 打开已经失效的回答流。
    if (options.recoverable() && page.active_assistant_message_id !== undefined && page.active_assistant_message_id !== messageId
      && (!snapshot?.settled || page.active_assistant_message_id)) {
      return restoreHistory(sessionId, signal, isCurrent, undefined, page)
    }

    // 查询途中可能刚好落库；旧快照里的占位行不能当作最终回答。
    if (!detachedId.value && !snapshot?.settled) {
      snapshot = selectTurn((await options.read(sessionId, signal)).data, messageId)
      if (!isCurrent()) return
    }
    if (!snapshot || options.findReply(messageId)?.is_completed) return
    if (!snapshot.settled && detachedId.value !== messageId) return

    options.merge(snapshot.rows)
    if (snapshot.settled) return

    pending.value = undefined
    await options.resume(sessionId, messageId)
  }

  return recover
}

// 一页可能还有旧的未完成回答。只认通知指定的持久化 ID，用 request_id 配对问题。
function selectTurn(rows: ChatMessage[], messageId: string) {
  const reply = rows.find(row => row.role === 'assistant' && row.id === messageId)
  if (!reply || reply.channel === 'im') return

  const questions = rows.filter(row => row.role === 'user' && reply.request_id && row.request_id === reply.request_id)
  const settled = Boolean(reply.is_completed) || reply.run_state === 'awaiting_input'
  return { rows: [...questions, reply], settled }
}
