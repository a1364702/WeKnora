import { del, get, patch, post, postUpload, put } from '@/utils/request'

export type ProjectStorage = 'local' | 'cloud'

export interface Project {
  id: string
  name: string
  storage_mode: ProjectStorage
  tool_preferences?: ProjectToolPreferences
}

export interface ProjectToolPreferences {
  /** 未设置时沿用智能体；空列表表示停用这一类工具。 */
  skill_names?: string[] | null
  mcp_service_ids?: string[] | null
}

export interface ProjectDirectory {
  id: string
  name: string
  device_id: string
  device_name: string
  online: boolean
  is_primary: boolean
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
export const PROJECTS_CHANGED = 'weknora:projects-changed'
const directoryURL = (projectId: string) => `/api/v1/local-projects/${encodeURIComponent(projectId)}/directories`
const filesURL = (projectId: string) => `${base}/${encodeURIComponent(projectId)}/files`

export function listProjects(scope: ProjectRequestScope) {
  return get<{ data: Project[] }>(base, scope)
}

export function createProject(name: string, storage_mode: ProjectStorage, scope: ProjectRequestScope) {
  return post<{ data: Project }>(base, { name, storage_mode }, scope)
}

export function updateProject(projectId: string, input: { name?: string; tool_preferences?: ProjectToolPreferences }, scope: ProjectRequestScope) {
  return patch<{ data: Project }>(`${base}/${encodeURIComponent(projectId)}`, input, scope)
}

export function removeProject(projectId: string, scope: ProjectRequestScope) {
  return del(`${base}/${encodeURIComponent(projectId)}`, undefined, scope)
}

export function archiveProjectSessions(projectId: string, scope: ProjectRequestScope) {
  return post(`${base}/${encodeURIComponent(projectId)}/archive-sessions`, {}, scope)
}

export function listProjectDirectories(projectId: string, scope: ProjectRequestScope) {
  return get<{ data: ProjectDirectory[] }>(directoryURL(projectId), scope)
}

export function setPrimaryProjectDirectory(projectId: string, directoryId: string, scope: ProjectRequestScope) {
  return put(`${directoryURL(projectId)}/${encodeURIComponent(directoryId)}/primary`, {}, scope)
}

export function removeProjectDirectory(projectId: string, directoryId: string, scope: ProjectRequestScope) {
  return del(`${directoryURL(projectId)}/${encodeURIComponent(directoryId)}`, undefined, scope)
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
