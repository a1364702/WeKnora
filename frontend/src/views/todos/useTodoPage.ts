import { computed, onScopeDispose, ref, shallowRef, watch, type Ref } from 'vue'
import type { Todo, TodoView, todoApi } from '@/api/todos'

const pageSize = 50

export function useTodoPage(
  accountId: Readonly<Ref<string>>,
  routeTodoId: Readonly<Ref<string>>,
  timezone: string,
  api: typeof todoApi,
  initialView: TodoView = 'inbox',
) {
  const view = ref<TodoView>(initialView)
  const todos = shallowRef<Todo[]>([])
  const loading = ref(false)
  const hasMore = ref(false)
  const listError = shallowRef<unknown>(null)
  const linkedId = ref('')
  const linkedTodo = shallowRef<Todo | null>(null)
  const linkedLoading = ref(false)
  const linkedError = shallowRef<unknown>(null)
  const visibleTodos = computed(() => {
    const linked = linkedTodo.value
    return linked ? [linked, ...todos.value.filter(todo => todo.id !== linked.id)] : todos.value
  })
  const writing = ref(false)
  let scope = new AbortController()
  let listRequest = 0
  let linkedRequest = 0
  let offset = 0

  async function load(append = false) {
    const expectedUserId = accountId.value
    if (!expectedUserId || (append && (loading.value || !hasMore.value))) return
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
      const page = await api.list({ view: view.value, timezone, limit: pageSize, offset }, signal, expectedUserId)
      if (!isCurrent()) return
      const existingIds = new Set(todos.value.map(todo => todo.id))
      // 详情已确认不存在时，迟到的列表不能把该待办重新加回去。
      const missing = todoErrorStatus(linkedError.value) === 404 ? linkedId.value : ''
      for (const todo of page) {
        if (todo.id === linkedId.value && todo.id !== missing) rememberLinkedTodo(todo)
      }
      todos.value = [...todos.value, ...page.filter(todo => todo.id !== missing && !existingIds.has(todo.id))]
      offset += page.length
      hasMore.value = page.length === pageSize
    } catch (error) {
      if (isCurrent()) listError.value = error
    } finally {
      if (isCurrent()) loading.value = false
    }
  }

  function rememberLinkedTodo(todo: Todo) {
    const current = linkedTodo.value
    // 提醒触发时间可在版本号不变时更新；同版本优先保留已触发状态。
    if (
      !current || todo.revision > current.revision ||
      (todo.revision === current.revision && todo.reminder_sent_at && !current.reminder_sent_at)
    ) {
      linkedTodo.value = todo
    }
  }

  function removeMissingTodo(id: string, error: unknown) {
    todos.value = todos.value.filter(todo => todo.id !== id)
    if (linkedId.value !== id || routeTodoId.value !== id) return
    ++linkedRequest
    linkedTodo.value = null
    linkedLoading.value = false
    linkedError.value = error
  }

  async function loadLinked(id = linkedId.value) {
    const expectedUserId = accountId.value
    const request = ++linkedRequest
    const { signal } = scope
    const isCurrent = () => !signal.aborted && request === linkedRequest && routeTodoId.value === id
    if (linkedId.value !== id) {
      linkedId.value = id
      linkedTodo.value = null
      linkedError.value = null
    } else if (todoErrorStatus(linkedError.value) !== 404) {
      linkedError.value = null
    }
    linkedLoading.value = !!id && !!expectedUserId
    if (!linkedLoading.value) return
    try {
      const todo = await api.detail(id, signal, expectedUserId)
      if (!isCurrent()) return
      linkedError.value = null
      rememberLinkedTodo(todo)
    } catch (error) {
      if (!isCurrent()) return
      if (todoErrorStatus(error) === 404) removeMissingTodo(id, error)
      else if (todoErrorStatus(linkedError.value) !== 404) linkedError.value = error
    } finally {
      if (isCurrent()) linkedLoading.value = false
    }
  }

  function selectView(next: TodoView) {
    if (next === view.value) return
    view.value = next
    void load()
    if (linkedId.value && todoErrorStatus(linkedError.value) !== 404) void loadLinked()
  }

  async function write(
    operation: (signal: AbortSignal, expectedUserId: string) => Promise<Todo | void>,
    onSuccess: () => void,
    onError: (error: unknown) => void,
    id?: string,
  ) {
    const expectedUserId = accountId.value
    if (!expectedUserId || writing.value) return
    const { signal } = scope
    writing.value = true
    try {
      const todo = await operation(signal, expectedUserId)
      if (signal.aborted) return
      if (!todo && id) {
        removeMissingTodo(id, { status: 404 })
      } else if (todo && linkedId.value === todo.id && routeTodoId.value === todo.id) {
        ++linkedRequest
        rememberLinkedTodo(todo)
        linkedLoading.value = false
        linkedError.value = null
      }
      onSuccess()
      void load()
    } catch (error) {
      if (signal.aborted) return
      const status = todoErrorStatus(error)
      if (status === 404 && id) {
        removeMissingTodo(id, error)
        void load()
      } else if (status === 409) {
        void load()
        if (id && linkedId.value === id && routeTodoId.value === id) void loadLinked()
      }
      onError(error)
    } finally {
      if (!signal.aborted) writing.value = false
    }
  }

  watch(accountId, (_, previousAccountId) => {
    scope.abort()
    scope = new AbortController()
    todos.value = []
    listError.value = null
    hasMore.value = false
    loading.value = false
    if (previousAccountId) linkedId.value = ''
    linkedTodo.value = null
    linkedLoading.value = false
    linkedError.value = null
    writing.value = false
  }, { flush: 'sync' })
  watch(accountId, () => {
    void load()
    if (linkedId.value && linkedId.value === routeTodoId.value) void loadLinked()
  }, { immediate: true })
  watch(routeTodoId, id => { void loadLinked(id) }, { immediate: true })
  onScopeDispose(() => scope.abort())

  return {
    view, todos, visibleTodos, loading, hasMore, listError, linkedId, linkedTodo, linkedLoading, linkedError, writing,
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

export function todoReminderState(todo: Todo | null, due: string, reminder: string) {
  const original = toLocalReminder(todo?.remind_at)
  const completed = todo?.status === 'completed'
  const unchanged = reminder === original
  return {
    completed,
    unchanged,
    clearsOldReminder: !completed && !!original && due !== (todo?.due_date ?? '') && (!reminder || unchanged),
    cannotEnableIM: !completed && !!original && unchanged && !!todo?.reminder_sent_at && !todo.remind_via_im,
  }
}
