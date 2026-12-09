import type { ProjectDirectory } from '@/api/projects'

interface DesktopCloudConfig {
  /** 客户端配置的云服务地址。 */
  server: string
  /** 控制本机文件入口是否可见，不表示当前账号已授权。 */
  localFiles: boolean
  /** SSE 使用的 HTTP 基地址；省略时沿用通用 API 基地址。 */
  streamBase?: string
}

/** 原生已创建并绑定的项目；响应不包含本机路径或设备凭证。 */
export interface DesktopFolderProject {
  /** 新建项目的服务端 ID。 */
  project_id: string
  /** 已授权此项目的本机设备 ID。 */
  device_id: string
  /** 项目展示名称。 */
  name: string
}

/** 原生设备接入状态；仅用于决定是否展示本机入口或连接提示。 */
export type DesktopDeviceStatus = 'connecting' | 'online' | 'unavailable' | 'authentication' | 'permission' | 'failed'

interface CloudBridge {
  SyncCloudDevice(token: string, userId: string, tenantId: string): Promise<void>
  GetCloudDeviceStatus(userId: string, tenantId: string): Promise<{
    /** 仅在线时用作本机设备标识。 */
    id: string
    /** 指定账号和空间下的设备接入状态。 */
    status: DesktopDeviceStatus
  }>
  EndCloudDevice(): Promise<void>
  CreateDesktopFolderProject(): Promise<DesktopFolderProject | null>
  AddDesktopProjectDirectory(projectId: string): Promise<ProjectDirectory | null>
  OpenDesktopProjectPrimaryDirectory(projectId: string): Promise<void>
  OpenCloudInBrowser(): Promise<void>
}

interface LiteBridge {
  GetAutoSetupToken(): Promise<string>
}

interface DesktopHost {
  __WEKNORA_DESKTOP_CLOUD__?: DesktopCloudConfig
  go?: { main?: { CloudApp?: Partial<CloudBridge>; App?: Partial<LiteBridge> } }
}

function browserHost(): object | undefined {
  return typeof window === 'undefined' ? undefined : window
}

/** 注入配置只用于识别运行环境和展示能力；账号与空间权限始终由服务端校验。 */
export function desktopCloudConfig(host = browserHost()): DesktopCloudConfig | undefined {
  return (host as DesktopHost | undefined)?.__WEKNORA_DESKTOP_CLOUD__
}

/** 桌面沙箱连接使用云服务地址，而非当前 WebView 的页面地址。 */
export function desktopCloudWebSocketBase(): string | undefined {
  return desktopCloudConfig()?.server.replace(/^http(s?):/, 'ws$1:')
}

/** 云端窗口仅使用 CloudApp，不回退到 Lite 的原生接口。 */
export function desktopCloudBridge(host = browserHost()) {
  return desktopCloudConfig(host) ? (host as DesktopHost).go?.main?.CloudApp : undefined
}

/** 本机文件方法还受宿主能力开关限制；浏览器回退不受该开关影响。 */
export function desktopDeviceBridge(host = browserHost()) {
  return desktopCloudConfig(host)?.localFiles === true ? desktopCloudBridge(host) : undefined
}

/** 本地初始化接口不提供给云端窗口。 */
export function desktopLiteBridge(host = browserHost()) {
  return desktopCloudConfig(host) ? undefined : (host as DesktopHost | undefined)?.go?.main?.App
}

interface DeviceSession {
  /** 当前登录的访问令牌，仅用于原生设备同步。 */
  token: string
  /** 已由 /auth/me 校准的登录账号。 */
  userId: string
  /** 当前生效的空间 ID，按原生接口要求传字符串。 */
  tenantId: string
}

/** 串行提交原生调用：跳过过时的同步，但已请求的登出必须先于任何重登同步完成。 */
export function createDesktopDeviceLifecycle(readCurrentSession: () => DeviceSession | null) {
  let generation = 0
  let pending = Promise.resolve()

  function enqueue(write: () => Promise<void> | undefined) {
    // 原生端断开失败时由租约兜底；失败不能阻止后续同步或登出。
    pending = pending.then(write).catch(() => {})
    return pending
  }

  return {
    sync() {
      const expected = ++generation
      return enqueue(() => {
        if (expected !== generation) return

        const bridge = desktopDeviceBridge()
        if (!bridge?.SyncCloudDevice || !bridge.EndCloudDevice) return

        // 等待期间可能刷新令牌或切换空间；提交时读取最新会话，不缓存旧凭据。
        const session = readCurrentSession()
        if (!session) return bridge.EndCloudDevice()
        return bridge.SyncCloudDevice(session.token, session.userId, session.tenantId)
      })
    },
    end() {
      generation += 1
      const bridge = desktopDeviceBridge()
      const end = bridge?.EndCloudDevice
      if (end) return enqueue(() => end.call(bridge))
    },
  }
}
