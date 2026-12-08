import { desktopDeviceBridge } from './desktop-cloud'

export type { DesktopFolderProject } from './desktop-cloud'

/** 仅在受信任的桌面前端显示授权入口；原生端创建项目，网页不接收绝对路径。 */
export function desktopFolderProjectPicker(host: object) {
  const bridge = desktopDeviceBridge(host)
  if (typeof bridge?.CreateDesktopFolderProject === 'function') return bridge.CreateDesktopFolderProject.bind(bridge)
}
