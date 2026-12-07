// 租户切换后的导航辅助函数。
//
// 使用完整导航重置租户范围内的 store、流和请求。
// 个人待办属于账号范围，可以保留在当前 URL 并重新加载。

import { updateMyPreferences } from '@/api/auth'
import { getApiBaseUrl } from '@/utils/api-base'

const SAFE_FALLBACK_PATH = '/platform/knowledge-bases'
export const TODO_BEFORE_TENANT_RELOAD = 'weknora:todo-before-tenant-reload'

export function tenantSwitchTargetPath(currentPath: string): string {
  if (/^\/(?:platform\/)?skill-packages(?:\/[^/]+)?\/?$/.test(currentPath)) return '/platform/skill-packages'
  return /^\/platform\/todos\/?$/i.test(currentPath) ? currentPath : SAFE_FALLBACK_PATH
}

export function navigateAfterTenantSwitch(): void {
  const base = getApiBaseUrl()
  const currentPath = window.location.pathname
  const routePath = currentPath.startsWith(`${base}/`) ? currentPath.slice(base.length) : ''
  const target = tenantSwitchTargetPath(routePath)
  if (target === routePath && /^\/platform\/todos\/?$/i.test(routePath)) {
    // 待办页在整页刷新前暂存草稿和待确认操作；reload 保留查询参数和锚点。
    window.dispatchEvent(new CustomEvent(TODO_BEFORE_TENANT_RELOAD))
    window.location.reload()
  } else {
    window.location.href = `${base}${target}`
  }
}

// 切换成功后的 toast 跨 hard reload 传递：调用方在 reload 前把信息塞进
// sessionStorage，App.vue 启动时 consume 一次再弹出。直接在 reload 前调
// NotifyPlugin 会被刷掉，根本来不及看清。
const PENDING_TOAST_KEY = 'weknora_pending_tenant_switch_toast'

export interface PendingTenantSwitchToast {
  name: string
  /** Human-readable role label, e.g. "所有者" / "Owner". Drives the role chip text. */
  role?: string
  /** Raw role enum, e.g. "owner". Drives the role chip color + icon. */
  roleEnum?: string
}

export function stashTenantSwitchToast(payload: PendingTenantSwitchToast): void {
  try {
    sessionStorage.setItem(PENDING_TOAST_KEY, JSON.stringify(payload))
  } catch {
    // sessionStorage 写失败（隐私模式等）就静默放弃，toast 是锦上添花
  }
}

export function consumePendingTenantSwitchToast(): PendingTenantSwitchToast | null {
  try {
    const raw = sessionStorage.getItem(PENDING_TOAST_KEY)
    if (!raw) return null
    sessionStorage.removeItem(PENDING_TOAST_KEY)
    const parsed = JSON.parse(raw)
    if (parsed && typeof parsed.name === 'string') {
      return {
        name: parsed.name,
        role: typeof parsed.role === 'string' ? parsed.role : undefined,
        roleEnum: typeof parsed.roleEnum === 'string' ? parsed.roleEnum : undefined,
      }
    }
    return null
  } catch {
    return null
  }
}

/**
 * Persist the user's "last active tenant" preference server-side so a
 * fresh login (new device, new refresh token, cleared browser) drops
 * them back into this workspace instead of always bouncing to their
 * home tenant.
 *
 * Conventions:
 *   - Pass the target tenant id when switching to a peer tenant.
 *   - Pass `null` (which sends `0`) when switching back to the home
 *     tenant — that clears the preference and reverts the user to the
 *     "always start at home" default.
 *
 * Fire-and-forget: callers usually trigger a full-page reload right
 * after; this returns the in-flight promise so callers can race it
 * against a small budget if they want best-effort completion before
 * navigation. Failures are logged but never thrown — losing one
 * persist is recoverable on the next switch.
 */
export function persistLastActiveTenantPreference(
  tenantId: number | null,
): Promise<void> {
  const payload = { last_active_tenant_id: tenantId == null ? 0 : tenantId }
  return updateMyPreferences(payload)
    .then((res) => {
      if (!res.success) {
        console.warn('persistLastActiveTenantPreference: server rejected update', res.message)
      }
    })
    .catch((err) => {
      console.warn('persistLastActiveTenantPreference: network/serialization error', err)
    })
}
