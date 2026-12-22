import {
  clearSessionMessages,
  delSession,
  pinSession,
  unpinSession,
  updateSession,
  type SessionSummary,
} from '@/api/chat'
import type { Change } from '@/types/change'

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
  removed?: boolean
}

export function notifySessionMutation(detail: SessionMutationDetail): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent<SessionMutationDetail>(SESSION_MUTATION_EVENT, { detail }))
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

export async function removeSession(sessionId: string): Promise<void> {
  ensureSuccess(await delSession(sessionId))
  notifySessionMutation({ sessionId, removed: true })
}
