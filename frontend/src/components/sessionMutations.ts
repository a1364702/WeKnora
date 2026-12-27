import {
  clearSessionMessages,
  delSession,
  pinSession,
  unpinSession,
  updateSession,
  type SessionSummary,
} from '@/api/chat'
import type { Change } from '@/types/change'
import { requestIdentity } from '../utils/requestContext'

export const SESSION_MUTATION_EVENT = 'weknora:session-mutation'

export interface SessionMutationPatch {
  version?: string
  title?: string
  is_pinned?: boolean
}

export interface SessionMutationDetail {
  sessionId: string
  created?: SessionSummary
  forked?: boolean
  remoteDeleted?: boolean
  patch?: SessionMutationPatch
  messagesCleared?: boolean
  /** 本机发起删除时为 true，失败或取消时为 false；成功仍用 removed 通知所有消费方。 */
  deleting?: boolean
  removed?: boolean
}

/** 删除失败时，已收到删除推送的侧栏可取消默认错误提示。 */
export function notifySessionMutation(detail: SessionMutationDetail): boolean {
  if (typeof window === 'undefined') return true
  return window.dispatchEvent(new CustomEvent<SessionMutationDetail>(SESSION_MUTATION_EVENT, {
    detail, cancelable: detail.deleting === false,
  }))
}

function ensureSuccess(response: any): any {
  if (!response?.success) {
    throw new Error(response?.message || 'session mutation failed')
  }
  return response
}

export async function renameSession(
  sessionId: string,
  title: Change<string>,
): Promise<any> {
  try {
    const { data } = ensureSuccess(await updateSession(sessionId, { title }))
    notifySessionMutation({ sessionId, patch: { title: data.title, version: data.version } })
    return data
  } catch (error: any) {
    if (error?.status === 409 || error?.$httpStatus === 409) notifySessionMutation({ sessionId })
    throw error
  }
}

export async function setSessionPinned(sessionId: string, pinned: boolean): Promise<void> {
  const result = ensureSuccess(pinned ? await pinSession(sessionId) : await unpinSession(sessionId))
  // 置顶时间与排序由列表回查取得，避免本机时钟影响顺序。
  notifySessionMutation({ sessionId, patch: { is_pinned: result.is_pinned } })
}

export async function clearSession(sessionId: string): Promise<void> {
  ensureSuccess(await clearSessionMessages(sessionId))
  notifySessionMutation({ sessionId, messagesCleared: true })
}

/** 返回 false 表示由远端删除通知接管提示，不把 HTTP 失败报成本机成功。 */
export async function removeSession(sessionId: string): Promise<boolean> {
  const signal = requestIdentity()?.signal
  notifySessionMutation({ sessionId, deleting: true })
  try {
    ensureSuccess(await delSession(sessionId))
  } catch (error) {
    signal?.throwIfAborted()
    if (!notifySessionMutation({ sessionId, deleting: false })) return false
    throw error
  }
  signal?.throwIfAborted()
  notifySessionMutation({ sessionId, removed: true })
  return true
}
