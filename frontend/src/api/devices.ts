import { del, get } from '@/utils/request'
import type { ProjectRequestScope } from '@/api/projects'
import type { ChatExecution, SessionExecutionTarget } from '@/api/chat'
import { executionDeviceError, resolveCurrentExecutionDevice } from '@/utils/composerExecution'
import { desktopCloudConfig } from '@/utils/desktop-cloud'

export interface DesktopDevice {
  id: string
  name: string
  online: boolean
  execution_kind?: 'local' | 'cloud'
  execution_online?: boolean
  revoked_at?: string | null
}

const base = '/api/v1/devices'

export function listDesktopDevices(scope: ProjectRequestScope) {
  return get<{ data: DesktopDevice[] }>(base, scope)
}

/** 每轮校验所选设备；保存偏好时可跳过在线状态检查，但仍需指定设备。 */
export async function resolveChatExecution(
  mode: SessionExecutionTarget,
  selectedId: string,
  scope?: ProjectRequestScope,
  checkOnline = true,
): Promise<{ ok: true; fields: ChatExecution } | { ok: false; error: string }> {
  if (mode === 'ordinary') return { ok: true, fields: { execution_target: 'ordinary' } }
  if (!scope) return { ok: false, error: 'projects.execution.deviceMissing' }

  if (mode === 'local' && desktopCloudConfig()) {
    const current = await resolveCurrentExecutionDevice(scope)
    if (!current.ok) return current
    selectedId = current.id
  }
  if (!selectedId) return { ok: false, error: 'projects.execution.deviceMissing' }
  if (checkOnline) {
    try {
      const response = await listDesktopDevices(scope)
      const error = executionDeviceError(mode, selectedId, response.data ?? [])
      if (error) return { ok: false, error }
    } catch {
      return { ok: false, error: 'projects.execution.devicesFailed' }
    }
  }
  return { ok: true, fields: { execution_target: mode, execution_device_id: selectedId } }
}

export function revokeDesktopDevice(id: string, scope: ProjectRequestScope) {
  return del(`${base}/${encodeURIComponent(id)}`, undefined, scope)
}
