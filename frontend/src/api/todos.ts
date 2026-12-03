import { get, patch, post } from '@/utils/request'

export type TodoView = 'inbox' | 'today' | 'upcoming' | 'completed'
export type TodoStatus = 'pending' | 'completed'

export interface Todo {
  id: string
  title: string
  notes: string
  due_date: string | null
  remind_at?: string | null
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
  source_url?: string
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
  async list(params: { view: TodoView; timezone: string; limit: number; offset: number }, signal: AbortSignal) {
    return unwrap(await get<TodoResponse<Todo[]>>(base, { params, signal })) ?? []
  },
  async detail(id: string, signal: AbortSignal) {
    return unwrap(await get<TodoResponse<Todo>>(`${base}/${encodeURIComponent(id)}`, { signal }))
  },
  async create(fields: TodoFields & { idempotency_key?: string }, signal: AbortSignal) {
    return unwrap(await post<TodoResponse<Todo>>(base, fields, { signal }))
  },
  async update(id: string, fields: Partial<TodoFields> & { revision: number; status?: TodoStatus }, signal: AbortSignal) {
    return unwrap(await patch<TodoResponse<Todo>>(`${base}/${encodeURIComponent(id)}`, fields, { signal }))
  },
}
