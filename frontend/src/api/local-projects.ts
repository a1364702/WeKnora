import { del, get, post } from '@/utils/request'
import type { ProjectRequestScope } from './projects'

export interface LocalProjectBinding {
  device_id: string
  device_name: string
  online: boolean
}

export interface LocalProjectJob {
  id: string
  path: string
  status: string
  content?: string
  created_at: string
}

const projectURL = (id: string) => `/api/v1/local-projects/${encodeURIComponent(id)}`

export function getLocalProjectBinding(id: string, scope: ProjectRequestScope) {
  return get<{ data: LocalProjectBinding | null }>(`${projectURL(id)}/binding`, scope)
}

export function removeLocalProjectBinding(id: string, scope: ProjectRequestScope) {
  return del(`${projectURL(id)}/binding`, undefined, scope)
}

export function listLocalProjectJobs(id: string, scope: ProjectRequestScope) {
  return get<{ data: LocalProjectJob[] }>(`${projectURL(id)}/jobs`, scope)
}

export function readLocalProjectFile(id: string, path: string, scope: ProjectRequestScope) {
  return post<{ data: LocalProjectJob }>(`${projectURL(id)}/jobs`, { path }, scope)
}
