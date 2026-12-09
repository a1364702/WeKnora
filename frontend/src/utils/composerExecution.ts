import type { DesktopDevice } from '@/api/devices'
import type { ProjectRequestScope } from '@/api/projects'
import type { SandboxConfigRecord } from '@/api/system'
import { desktopDeviceBridge } from './desktop-cloud'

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

/** 远程沙箱侧栏只为支持图形桌面的配置显示桌面视图。 */
export function supportsRemoteSandboxDesktop(config: SandboxConfigRecord) {
  return (config.sandbox_type === 'cube' || config.sandbox_type === 'e2b') && Boolean(config.config?.desktop_enabled)
}
