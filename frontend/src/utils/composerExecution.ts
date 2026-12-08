import { shallowReactive } from 'vue'
import type { DesktopDevice } from '@/api/devices'
import type { LocalProjectOperation, LocalProjectTask } from '@/api/local-projects'
import type { ProjectRequestScope } from '@/api/projects'
import type { SandboxConfigRecord } from '@/api/system'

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
