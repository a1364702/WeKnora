import { get, patch, post, postUpload } from '@/utils/request'

export type ProjectStorage = 'local' | 'cloud'

export interface Project {
  id: string
  name: string
  storage_mode: ProjectStorage
}

export interface ProjectFile {
  id: string
  name: string
  size: number
  created_at: string
}

export interface ProjectRequestScope {
  expectedUserId: string
  expectedTenantId: number
  signal?: AbortSignal
}

const base = '/api/v1/projects'
const filesURL = (projectId: string) => `${base}/${encodeURIComponent(projectId)}/files`

export function listProjects(scope: ProjectRequestScope) {
  return get<{ data: Project[] }>(base, scope)
}

export function createProject(name: string, storage_mode: ProjectStorage, scope: ProjectRequestScope) {
  return post<{ data: Project }>(base, { name, storage_mode }, scope)
}

export function moveSessionToProject(sessionId: string, projectId: string | null, scope: ProjectRequestScope) {
  return patch<{ data: { id: string; project_id: string | null } }>(
    `/api/v1/sessions/${encodeURIComponent(sessionId)}/project`, { project_id: projectId }, scope,
  )
}

export function listProjectFiles(projectId: string, scope: ProjectRequestScope) {
  return get<{ data: ProjectFile[] }>(filesURL(projectId), scope)
}

export function uploadProjectFile(projectId: string, file: File, scope: ProjectRequestScope): Promise<{ data: ProjectFile }> {
  const form = new FormData()
  form.append('file', file)
  return postUpload(filesURL(projectId), form, undefined, scope)
}

export async function downloadProjectFile(projectId: string, file: ProjectFile, scope: ProjectRequestScope) {
  const path = `${filesURL(projectId)}/${encodeURIComponent(file.id)}/download`
  const blob = await get<Blob>(path, { ...scope, responseType: 'blob' })
  if (scope.signal?.aborted) return
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = file.name
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
