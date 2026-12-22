/** 当前标签页的一次空间访问。离开再切回同一空间也会创建新的信号。 */
export interface WorkspaceContext {
  readonly userId: string
  readonly tenantId: number
  readonly signal: AbortSignal
}

// 由 AuthStore 同步更新。通信模块不直接引入 Store，避免请求层和登录 API 循环依赖。
let account: { userId: string; controller: AbortController } | undefined
let workspace: WorkspaceContext | undefined
let workspaceController: AbortController | undefined

export function setRequestIdentity(
  userId: string,
  tenantId: number | null,
): WorkspaceContext | undefined {
  if (account?.userId !== userId) {
    account?.controller.abort()
    account = userId ? { userId, controller: new AbortController() } : undefined
  }
  if (workspace && workspace.userId === userId && workspace.tenantId === tenantId) {
    return workspace
  }

  workspaceController?.abort()
  workspaceController = undefined
  workspace = undefined
  if (account && tenantId) {
    workspaceController = new AbortController()
    workspace = { userId, tenantId, signal: workspaceController.signal }
  }
  return workspace
}

/** 仅绑定账号的操作（例如个人待办）可以跨空间继续。 */
export function requestIdentity(accountOnly = false) {
  if (!account) return undefined
  if (!accountOnly && workspace) return workspace
  return {
    userId: account.userId,
    tenantId: undefined,
    signal: account.controller.signal,
  }
}

/** 凭据可由其他标签页续期，访问租户始终来自本页。 */
export function readRequestCredentials() {
  const identity = requestIdentity()
  if (!identity || identity.signal.aborted) return undefined
  try {
    const token = localStorage.getItem('weknora_token')
    const user = JSON.parse(localStorage.getItem('weknora_user') || 'null')
    if (!token || user?.id !== identity.userId) return undefined
    return {
      token,
      tenantId: String(identity.tenantId ?? ''),
      signal: identity.signal,
    }
  } catch {
    return undefined
  }
}

export function isRequestCanceled(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  return (
    ('code' in error && error.code === 'ERR_CANCELED')
    || (
      'name' in error
      && (error.name === 'AbortError' || error.name === 'AuthSessionChangedError')
    )
  )
}
