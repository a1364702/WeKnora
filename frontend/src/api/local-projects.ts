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

export interface LocalProjectTask {
  /** 仅支持列目录和读取文本，不提交写入或命令执行。 */
  operation: LocalProjectOperation
  /** 相对于已授权目录；仅列目录时可用 `.` 表示根目录。 */
  path: string
  /** 预期的执行设备；必须与服务端当前项目绑定一致。 */
  device_id: string
  directory_id?: string
}

const projectURL = (id: string) => `/api/v1/local-projects/${encodeURIComponent(id)}`

export function getLocalProjectBinding(id: string, scope: ProjectRequestScope) {
  return get<{ data: LocalProjectBinding | null }>(`${projectURL(id)}/binding`, scope)
}

export function removeLocalProjectBinding(id: string, scope: ProjectRequestScope) {
  return del(`${projectURL(id)}/binding`, undefined, scope)
}

/** 指定会话时仅查询该会话；省略时查询未归属任何会话的项目任务。 */
export function listLocalProjectJobs(id: string, scope: ProjectRequestScope, sessionId?: string) {
  const query = sessionId ? `?${new URLSearchParams({ session_id: sessionId })}` : ''
  return get<{ data: LocalProjectJob[] }>(`${projectURL(id)}/jobs${query}`, scope)
}

export function readLocalProjectFile(id: string, path: string, scope: ProjectRequestScope) {
  return post<{ data: LocalProjectJob }>(`${projectURL(id)}/jobs`, { path }, scope)
}

/** 会话内的任务必须同时绑定原会话与用户选定的设备，不复用聊天发送路径。 */
export function submitLocalProjectTask(
  id: string,
  sessionId: string,
  task: LocalProjectTask,
  scope: ProjectRequestScope,
) {
  return post<{ data: LocalProjectJob }>(`${projectURL(id)}/jobs`, { ...task, session_id: sessionId }, scope)
}
