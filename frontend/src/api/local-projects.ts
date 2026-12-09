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
  /** 所属会话；项目级历史中的未归属任务不带此字段。 */
  session_id?: string
  /** 任务执行的操作；旧记录省略时按文件读取展示。 */
  operation?: LocalProjectOperation
  content?: string
  /** 列目录成功时返回直接子项，不包含绝对路径。 */
  entries?: {
    /** 仅为目录项名称，不含上级目录。 */
    name: string
    /** 区分普通文件与子目录，供列表展示。 */
    kind: 'file' | 'directory'
  }[]
  /** 为 true 时列表只包含部分目录项，不代表目录的全部内容。 */
  truncated?: boolean
  created_at: string
}

export type LocalProjectOperation = 'read' | 'list'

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
