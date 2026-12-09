import { shallowReactive } from 'vue'
import type { DesktopDevice } from '@/api/devices'
import type { LocalProjectOperation, LocalProjectTask } from '@/api/local-projects'
import type { ProjectRequestScope } from '@/api/projects'
import type { SandboxConfigRecord } from '@/api/system'
import { desktopDeviceBridge } from './desktop-cloud'

/** 失败的首个任务只在当前前端进程中保留，不把用户路径放进 URL 或持久存储。 */
export const firstLocalTaskDrafts = shallowReactive(new Map<string, LocalProjectTask>())

/** 以账号、空间、会话和项目共同隔离草稿，即使切换目标也不会串用路径。 */
export function localTaskDraftKey(scope: ProjectRequestScope, sessionId: string, projectId: string) {
  return JSON.stringify([scope.expectedUserId, scope.expectedTenantId, sessionId, projectId])
}

/** 可选列表只展示未撤销的在线设备；在线状态不代表拥有项目授权。 */
export function onlineDesktopDevices(devices: DesktopDevice[]) {
  return devices.filter(device => device.online && !device.revoked_at)
}

/** 只列出已注册为执行端的设备；离线设备仍可识别，避免丢失已保存的选择。 */
export function executionDevices(devices: DesktopDevice[]) {
  return devices.filter(device => !device.revoked_at && (device.execution_kind === 'local' || device.execution_kind === 'cloud'))
}

export function executionDeviceError(mode: 'local' | 'cloud', id: string, devices: DesktopDevice[]) {
  const device = devices.find(item => item.id === id && item.execution_kind === mode && !item.revoked_at)
  if (!device) return 'projects.execution.deviceMissing'
  if (device.execution_online !== true) return 'projects.execution.deviceOffline'
}

/** 通过原生桥读取当前账号和空间的桌面设备 ID，不复用网页端的选择。 */
export async function resolveCurrentExecutionDevice(
  scope: ProjectRequestScope,
): Promise<{ ok: true; id: string } | { ok: false; error: string }> {
  const bridge = desktopDeviceBridge()
  if (!bridge?.GetCloudDeviceStatus) return { ok: false, error: 'projects.execution.connection.unavailable' }

  try {
    const device = await bridge.GetCloudDeviceStatus(scope.expectedUserId, String(scope.expectedTenantId))
    if (device.status === 'online' && device.id) return { ok: true, id: device.id }
    if (device.status !== 'online') return { ok: false, error: `projects.execution.connection.${device.status}` }
  } catch {}
  return { ok: false, error: 'projects.execution.connection.failed' }
}

/** 输入校验仅用于构造任务；目录范围和设备绑定仍由服务端和执行设备校验。 */
export function localProjectTask(
  operation: LocalProjectOperation,
  value: string,
  deviceId: string,
): LocalProjectTask | undefined {
  const path = value.trim() || (operation === 'list' ? '.' : '')
  if (!deviceId || !path || (operation === 'read' && path === '.')) return
  if (/[\\:\x00-\x1f\x7f]/.test(path)) return
  if (path !== '.' && path.split('/').some(part => !part || part === '.' || part === '..')) return

  return { operation, path, device_id: deviceId }
}

/** 云电脑必须对应已知的远程图形桌面，不用本机、终端或默认沙箱替代。 */
export function supportsRemoteSandboxDesktop(config: SandboxConfigRecord) {
  return (config.sandbox_type === 'cube' || config.sandbox_type === 'e2b') && Boolean(config.config?.desktop_enabled)
}

/** 只匹配智能体明确绑定的沙箱，不用其他可用沙箱替代。 */
export function cloudComputerConfig(configs: SandboxConfigRecord[], configId?: string) {
  return configs.find(config => config.id === configId && supportsRemoteSandboxDesktop(config))
}
