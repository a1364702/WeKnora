import { del, get, patch, post, postUpload, put } from '@/utils/request'
import type { ConfigSkillFileContent, ConfigSkillFileEntry } from '@/api/system'

export interface SkillPackageReference {
  knowledge_base_id: string
  knowledge_base_name: string
  document_id?: string
  document_name?: string
  source: 'direct' | 'manual' | 'markdown'
}

export interface SkillPackage {
  id: string
  name: string
  version?: string
  description?: string
  updated_at: string
  references?: SkillPackageReference[]
}

export interface SkillPackageDetail extends SkillPackage {
  revision: number
}

export interface SkillPackageFilePatch {
  revision: number
  files?: Record<string, string>
  delete_files?: string[]
}

export interface SkillPackageInspection {
  name: string
  version?: string
  description?: string
  file_count: number
  existing?: Pick<SkillPackage, 'id' | 'name' | 'version'> | null
}

export interface SkillPackageFilters {
  q?: string
  knowledge_base_id?: string
  document_id?: string
}

export interface SkillPackageAuthScope {
  expectedUserId: string
  expectedTenantId: number
}

type SkillPackageRequestScope = SkillPackageAuthScope & { signal: AbortSignal }

const base = '/api/v1/skill-packages'
const packageURL = (id: string) => `${base}/${encodeURIComponent(id)}`

export const skillPackagePath = (id: string) => `/skill-packages/${encodeURIComponent(id)}`

export function listSkillPackages(params: SkillPackageFilters, signal?: AbortSignal) {
  return get<{ data: SkillPackage[] }>(base, { params, signal })
}

export function getSkillPackage(id: string, scope: SkillPackageRequestScope) {
  return get<{ data: SkillPackageDetail }>(packageURL(id), scope)
}

export function listSkillPackageFiles(id: string, scope: SkillPackageRequestScope) {
  return get<{ data: ConfigSkillFileEntry[] }>(`${packageURL(id)}/files`, scope)
}

export function getSkillPackageFile(id: string, path: string, scope: SkillPackageRequestScope) {
  return get<{ data: ConfigSkillFileContent }>(`${packageURL(id)}/file`, { params: { path }, ...scope })
}

export function createSkillPackage(files: Record<string, string>, scope: SkillPackageRequestScope) {
  return post<{ data: SkillPackageDetail }>(`${base}/files`, { files }, scope)
}

export function patchSkillPackageFiles(id: string, changes: SkillPackageFilePatch, scope: SkillPackageRequestScope) {
  return patch<{ data: SkillPackageDetail }>(packageURL(id), changes, scope)
}

export async function downloadSkillPackage(item: SkillPackage, signal: AbortSignal) {
  const blob = await get<Blob>(`${packageURL(item.id)}/download`, { responseType: 'blob', signal })
  if (signal.aborted) return
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `${item.name}.zip`
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function inspectSkillPackage(file: File, scope: SkillPackageRequestScope): Promise<{ data: SkillPackageInspection }> {
  const form = new FormData()
  form.append('file', file)
  return postUpload(`${base}/inspect`, form, undefined, scope)
}

export function uploadSkillPackage(
  file: File,
  { replaceId, kbId, ...scope }: SkillPackageRequestScope & { replaceId?: string; kbId?: string },
): Promise<{ data: SkillPackage }> {
  const form = new FormData()
  form.append('file', file)
  if (replaceId) form.append('replace_id', replaceId)
  if (kbId) form.append('knowledge_base_id', kbId)
  return postUpload(base, form, undefined, scope)
}

export function deleteSkillPackage(id: string, scope: SkillPackageRequestScope) {
  return del(packageURL(id), undefined, scope)
}

export function setSkillPackageReference(id: string, kbId: string, documentId: string | undefined, linked: boolean, scope: SkillPackageRequestScope) {
  const target = documentId ? `documents/${encodeURIComponent(documentId)}` : `knowledge-bases/${encodeURIComponent(kbId)}`
  const url = `${packageURL(id)}/${target}`
  return linked ? put(url, {}, scope) : del(url, undefined, scope)
}
