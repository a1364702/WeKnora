import { del, get, patch, post } from '@/utils/request'

export type TodoView = 'inbox' | 'today' | 'upcoming' | 'completed'
export type TodoStatus = 'pending' | 'completed'

export interface Todo {
  id: string
  title: string
  notes: string
  due_date: string | null
  remind_at?: string | null
  remind_via_im?: boolean
  reminder_sent_at?: string | null
  reminder_confirmed_at?: string | null
  source_url: string
  status: TodoStatus
  revision: number
  created_at: string
  updated_at: string
}

export interface TodoFields {
  title: string
  notes?: string
  due_date?: string
  remind_at?: string
  remind_via_im?: boolean
  source_url?: string
}

interface TodoPreferences {
  receive_im_reminders: boolean
}

type TodoResponse<T> =
  | { success: true; data: T }
  | { success: false; message?: string; error?: { message?: string } | string }

const base = '/api/v1/todos'

function unwrap<T>(response: TodoResponse<T>): T {
  if (response.success) return response.data
  throw new Error((typeof response.error === 'string' ? response.error : response.error?.message)
    || response.message)
}

export const todoApi = {
  async list(
    params: { view: TodoView; timezone: string; limit: number; offset: number },
    signal: AbortSignal,
    expectedUserId: string,
  ) {
    return unwrap(await get<TodoResponse<Todo[]>>(base, { params, signal, expectedUserId })) ?? []
  },
  async detail(id: string, signal: AbortSignal, expectedUserId: string) {
    return unwrap(await get<TodoResponse<Todo>>(`${base}/${encodeURIComponent(id)}`, { signal, expectedUserId }))
  },
  async create(
    fields: TodoFields & { idempotency_key?: string },
    signal: AbortSignal,
    expectedUserId: string,
    expectedTenantId?: number,
  ) {
    return unwrap(await post<TodoResponse<Todo>>(base, fields, { signal, expectedUserId, expectedTenantId }))
  },
  async update(
    id: string,
    fields: Partial<TodoFields> & { revision: number; status?: TodoStatus },
    signal: AbortSignal,
    expectedUserId: string,
  ) {
    return unwrap(await patch<TodoResponse<Todo>>(`${base}/${encodeURIComponent(id)}`, fields, { signal, expectedUserId }))
  },
}

export async function deleteTodo(id: string, revision: number, signal: AbortSignal, expectedUserId: string) {
  await del(`${base}/${encodeURIComponent(id)}`, undefined, { params: { revision }, signal, expectedUserId })
}

// 提醒接收偏好属于账号，请求只校验账号，不限制当前空间。
export const todoPreferencesApi = {
  async get(signal: AbortSignal, expectedUserId: string) {
    return unwrap(await get<TodoResponse<TodoPreferences>>(`${base}/preferences`, { signal, expectedUserId }))
  },
  async update(receiveIMReminders: boolean, signal: AbortSignal, expectedUserId: string) {
    return unwrap(await patch<TodoResponse<TodoPreferences>>(`${base}/preferences`, {
      receive_im_reminders: receiveIMReminders,
    }, { signal, expectedUserId }))
  },
}
