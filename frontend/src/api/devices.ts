import { del, get, post } from '@/utils/request'
import type { ProjectRequestScope } from '@/api/projects'

export interface DesktopDevice {
  id: string
  name: string
  online: boolean
  revoked_at?: string | null
}

export interface DevicePairing {
  code: string
  expires_at: string
}

const base = '/api/v1/devices'

export function listDesktopDevices(scope: ProjectRequestScope) {
  return get<{ data: DesktopDevice[] }>(base, scope)
}

export function createDevicePairing(scope: ProjectRequestScope) {
  return post<{ data: DevicePairing }>(`${base}/pairings`, {}, scope)
}

export function revokeDesktopDevice(id: string, scope: ProjectRequestScope) {
  return del(`${base}/${encodeURIComponent(id)}`, undefined, scope)
}
