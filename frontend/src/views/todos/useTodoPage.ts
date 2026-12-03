import { onScopeDispose, ref, shallowRef, watch, type Ref } from 'vue'
import type { Todo, TodoView, todoApi } from '@/api/todos'

const pageSize = 50

export function useTodoPage(
  context: Readonly<Ref<string>>,
  routeTodoId: Readonly<Ref<string>>,
  timezone: string,
  api: typeof todoApi,
) {
  const view = ref<TodoView>('inbox')
  const todos = shallowRef<Todo[]>([])
  const loading = ref(false)
  const hasMore = ref(false)
  const listError = shallowRef<unknown>(null)
  const linkedId = ref('')
  const linkedTodo = shallowRef<Todo | null>(null)
  const linkedLoading = ref(false)
  const linkedError = shallowRef<unknown>(null)
  const writing = ref(false)
  let scope = new AbortController()
  let listRequest = 0
  let linkedRequest = 0
  let offset = 0

  async function load(append = false) {
    if (!context.value || (append && (loading.value || !hasMore.value))) return
    const { signal } = scope
    const request = ++listRequest
    const isCurrent = () => !signal.aborted && request === listRequest
    loading.value = true
    listError.value = null
    if (!append) {
      offset = 0
      hasMore.value = false
      todos.value = []
    }
    try {
      const page = await api.list({ view: view.value, timezone, limit: pageSize, offset }, signal)
      if (!isCurrent()) return
      const existingIds = new Set(todos.value.map(todo => todo.id))
      todos.value = [...todos.value, ...page.filter(todo => !existingIds.has(todo.id))]
      offset += page.length
      hasMore.value = page.length === pageSize
    } catch (error) {
      if (isCurrent()) listError.value = error
    } finally {
      if (isCurrent()) loading.value = false
    }
  }

  async function loadLinked(id = linkedId.value) {
    const request = ++linkedRequest
    const { signal } = scope
    const isCurrent = () => !signal.aborted && request === linkedRequest && routeTodoId.value === id
    linkedId.value = id
    linkedTodo.value = null
    linkedError.value = null
    linkedLoading.value = !!id && !!context.value
    if (!linkedLoading.value) return
    try {
      const todo = await api.detail(id, signal)
      if (isCurrent()) linkedTodo.value = todo
    } catch (error) {
      if (isCurrent()) linkedError.value = error
    } finally {
      if (isCurrent()) linkedLoading.value = false
    }
  }

  function selectView(next: TodoView) {
    if (next === view.value) return
    view.value = next
    void load()
  }

  async function write(
    operation: (signal: AbortSignal) => Promise<Todo>,
    onSuccess: () => void,
    onError: (error: unknown) => void,
    id?: string,
  ) {
    if (!context.value || writing.value) return
    const { signal } = scope
    writing.value = true
    try {
      const todo = await operation(signal)
      if (signal.aborted) return
      if (linkedId.value === todo.id && routeTodoId.value === todo.id) {
        ++linkedRequest
        linkedTodo.value = todo
        linkedLoading.value = false
        linkedError.value = null
      }
      onSuccess()
      void load()
    } catch (error) {
      if (signal.aborted) return
      if (todoErrorStatus(error) === 409) {
        void load()
        if (id && linkedId.value === id && routeTodoId.value === id) void loadLinked()
      }
      onError(error)
    } finally {
      if (!signal.aborted) writing.value = false
    }
  }

  watch(context, (_, previousContext) => {
    scope.abort()
    scope = new AbortController()
    todos.value = []
    listError.value = null
    hasMore.value = false
    loading.value = false
    if (previousContext) linkedId.value = ''
    linkedTodo.value = null
    linkedLoading.value = false
    linkedError.value = null
    writing.value = false
  }, { flush: 'sync' })
  watch(context, () => {
    void load()
    if (linkedId.value && linkedId.value === routeTodoId.value) void loadLinked()
  }, { immediate: true })
  watch(routeTodoId, id => { void loadLinked(id) }, { immediate: true })
  onScopeDispose(() => scope.abort())

  return {
    view, todos, loading, hasMore, listError, linkedId, linkedTodo, linkedLoading, linkedError, writing,
    load, loadLinked, selectView, write,
  }
}

export function todoErrorStatus(error: unknown) {
  return (error as { $httpStatus?: number; status?: number } | null)?.$httpStatus
    ?? (error as { status?: number } | null)?.status
}

export function toLocalReminder(instant?: string | null) {
  if (!instant) return ''
  const date = new Date(instant)
  if (!Number.isFinite(date.valueOf())) return ''
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}
