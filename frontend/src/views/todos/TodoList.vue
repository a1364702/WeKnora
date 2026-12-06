<template>
  <main class="todo-page">
    <header class="todo-header" style="--wails-draggable: drag">
      <h2><t-icon name="task" size="24px" aria-hidden="true" />{{ t('todos.title') }}</h2>
      <t-button theme="primary" :disabled="writing || !accountId" style="--wails-draggable: no-drag" @click="openEditor()">
        <template #icon><t-icon name="add" /></template>
        {{ t('todos.add') }}
      </t-button>
    </header>

    <div class="todo-views" role="group" :aria-label="t('todos.viewsLabel')">
      <t-button v-for="option in views" :key="option.value" :aria-pressed="view === option.value"
        :theme="view === option.value ? 'primary' : 'default'" :variant="view === option.value ? 'light' : 'text'"
        @click="selectView(option.value)">
        {{ option.label }}
      </t-button>
    </div>

    <div class="todo-content">
      <section v-if="linkedId" class="todo-link" :aria-label="t('todos.linkedTask')">
        <div class="todo-link__heading">
          <strong>{{ t('todos.linkedTask') }}</strong>
          <t-button size="small" variant="text" theme="default" @click="dismissLink">
            {{ t('common.close') }}
          </t-button>
        </div>
        <div v-if="linkedLoading && !linkedTodo" class="todo-state" role="status">
          <t-loading :text="t('common.loading')" />
        </div>
        <div v-else-if="linkedError" class="todo-state" role="alert">
          <p>{{ todoErrorStatus(linkedError) === 404 ? t('todos.notFound') : errorMessage(linkedError, t('todos.loadFailed')) }}</p>
          <t-button v-if="todoErrorStatus(linkedError) !== 404" variant="outline" @click="loadLinked()">
            {{ t('common.retry') }}
          </t-button>
        </div>
      </section>

      <ul v-if="visibleTodos.length" class="todo-list" :aria-label="currentView.label">
        <li v-for="todo in visibleTodos" :key="todo.id" class="todo-row"
          :class="{ 'todo-row--linked': todo.id === linkedTodo?.id, 'todo-row--completed': todo.status === 'completed' }">
          <div class="todo-row__copy">
            <h3>{{ todo.title }}</h3>
            <p v-if="todo.notes" class="todo-row__notes">{{ todo.notes }}</p>
            <div v-if="todo.due_date || todo.remind_at || todo.status === 'completed'" class="todo-row__meta">
              <span v-if="todo.status === 'completed'"><t-icon name="check" aria-hidden="true" />{{ t('todos.completed') }}</span>
              <span v-if="todo.due_date"><t-icon name="calendar" aria-hidden="true" />
                {{ t('todos.due') }} <time :datetime="todo.due_date">{{ formatDueDate(todo.due_date) }}</time>
              </span>
              <span v-if="todo.status !== 'completed' && todo.remind_at"><t-icon name="notification" aria-hidden="true" />
                {{ t('todos.reminder') }} <time :datetime="todo.remind_at">{{ formatReminder(todo.remind_at) }}</time>
              </span>
            </div>
          </div>
          <div class="todo-row__actions">
            <t-button variant="text" theme="default" :disabled="writing" :title="t('common.edit')"
              :aria-label="`${t('common.edit')}: ${todo.title}`" @click="openEditor(todo)">
              <template #icon><t-icon name="edit" /></template>
            </t-button>
            <t-button variant="outline" theme="default" :disabled="writing" :loading="pendingStatusId === todo.id"
              :aria-label="`${statusLabel(todo)}: ${todo.title}`" @click="toggleStatus(todo)">
              <template #icon><t-icon :name="todo.status === 'completed' ? 'rollback' : 'check'" /></template>
              {{ statusLabel(todo) }}
            </t-button>
            <t-button variant="text" theme="danger" :disabled="writing" :title="t('common.delete')"
              :aria-label="`${t('common.delete')}: ${todo.title}`" @click="confirmDelete(todo)">
              <template #icon><t-icon name="delete" /></template>
            </t-button>
          </div>
        </li>
      </ul>

      <div v-if="loading" class="todo-state" role="status"><t-loading :text="t('common.loading')" /></div>
      <div v-else-if="listError" class="todo-state" role="alert">
        <p>{{ errorMessage(listError, t('todos.loadFailed')) }}</p>
        <t-button variant="outline" @click="load(hasMore)">{{ t('common.retry') }}</t-button>
      </div>
      <div v-else-if="!todos.length" class="todo-state todo-state--empty">
        <t-empty :description="currentView.empty" />
      </div>
      <div v-else-if="hasMore" class="todo-state">
        <t-button variant="outline" @click="load(true)">{{ t('common.loadMore') }}</t-button>
      </div>
    </div>

    <t-dialog :visible="editorVisible" :header="editorTitle" role="dialog" aria-modal="true" :aria-label="editorTitle" :footer="false"
      width="min(520px, calc(100vw - 24px))" attach="body" :close-btn="!writing"
      :close-on-esc-keydown="!writing" :close-on-overlay-click="false" @close="closeEditor">
      <form class="todo-form" @submit.prevent="save">
        <label>{{ t('todos.taskTitle') }}
          <input v-model="draft.title" class="todo-field" required maxlength="250" :disabled="writing" />
        </label>
        <label>{{ t('todos.notes') }}
          <textarea v-model="draft.notes" class="todo-field" rows="4" maxlength="8000" :disabled="writing" />
        </label>
        <div class="todo-form__dates">
          <label>{{ t('todos.due') }}
            <input :value="draft.due" class="todo-field" type="date" :disabled="writing"
              @input="updateDue(($event.target as HTMLInputElement).value)" />
          </label>
          <label v-if="!reminderState.completed">{{ t('todos.reminder') }}
            <input v-model="draft.reminder" class="todo-field" type="datetime-local" :disabled="writing"
              @input="reminderClearedByDue = false" />
          </label>
        </div>
        <p v-if="reminderState.clearsOldReminder" class="todo-form__hint" role="status">{{ t('todos.dueClearsReminder') }}</p>
        <t-checkbox v-if="!reminderState.completed && draft.reminder && !reminderState.clearsOldReminder"
          v-model="draft.remindViaIM" :disabled="writing || reminderState.cannotEnableIM">
          {{ t('todos.remindViaIM') }}
        </t-checkbox>
        <p v-if="reminderState.cannotEnableIM && !reminderState.clearsOldReminder" class="todo-form__hint" role="status">
          {{ t('todos.reminderAlreadyTriggered') }}
        </p>
        <p v-if="editorError" class="todo-form__error" role="alert">{{ editorError }}</p>
        <div class="todo-form__actions">
          <t-button variant="outline" theme="default" :disabled="writing" @click="closeEditor">{{ t('common.cancel') }}</t-button>
          <t-button theme="primary" type="submit" :loading="writing" :disabled="!draft.title.trim() || editorBlocked">
            {{ t('common.save') }}
          </t-button>
        </div>
      </form>
    </t-dialog>
    <t-dialog :visible="!!pendingDelete" :header="t('common.confirmDelete')" :body="pendingDelete?.todo.title"
      :confirm-btn="{ content: t('common.delete'), theme: 'danger' }" :cancel-btn="t('common.cancel')"
      @confirm="removeTodo" @close="pendingDelete = null" />
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import { deleteTodo, todoApi, type Todo, type TodoFields, type TodoView } from '@/api/todos'
import { useAuthStore } from '@/stores/auth'
import { generateRandomString } from '@/utils'
import { TODO_BEFORE_TENANT_RELOAD } from '@/utils/tenantSwitch'
import { toLocalReminder, todoErrorStatus, todoReminderState, useTodoPage } from './useTodoPage'

const emptyDraft = { title: '', notes: '', due: '', reminder: '', remindViaIM: false }
type DeleteConfirmation = { todo: Todo; expectedUserId: string }
type CreateAttempt = { payload: string; key: string }
type SwitchState = {
  accountId: string
  view: TodoView
  pendingDelete: DeleteConfirmation | null
  editor?: {
    editing: Todo | null
    draft: typeof emptyDraft
    error: string
    blocked: boolean
    reminderClearedByDue: boolean
    createAttempt?: CreateAttempt
  }
}
const switchStateKey = 'weknora:todo-tenant-switch'
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const accountId = computed(() => route.name === 'todoList' && auth.isLoggedIn ? auth.currentUserId : '')
const switchState = consumeSwitchState()
const restoredEditor = switchState?.editor
const routeTodoId = computed(() => typeof route.query.todoId === 'string' ? route.query.todoId : '')
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const {
  view, todos, visibleTodos, loading, hasMore, listError, linkedId, linkedTodo, linkedLoading, linkedError, writing,
  load, loadLinked, selectView, write,
} = useTodoPage(accountId, routeTodoId, timezone, todoApi, switchState?.view)

const views = computed<{ value: TodoView; label: string; empty: string }[]>(() => [
  { value: 'inbox', label: t('todos.inbox'), empty: t('todos.emptyInbox') },
  { value: 'today', label: t('todos.today'), empty: t('todos.emptyToday') },
  { value: 'upcoming', label: t('todos.upcoming'), empty: t('todos.emptyUpcoming') },
  { value: 'completed', label: t('todos.completed'), empty: t('todos.emptyCompleted') },
])
const currentView = computed(() => views.value.find(option => option.value === view.value)!)
const editorVisible = ref(!!restoredEditor)
const editing = ref<Todo | null>(restoredEditor?.editing ?? null)
const editorTitle = computed(() => editing.value ? t('todos.edit') : t('todos.add'))
const editorError = ref(restoredEditor?.error ?? '')
const editorBlocked = ref(restoredEditor?.blocked ?? false)
const pendingStatusId = ref('')
const pendingDelete = shallowRef<DeleteConfirmation | null>(switchState?.pendingDelete ?? null)
const reminderClearedByDue = ref(restoredEditor?.reminderClearedByDue ?? false)
const draft = reactive({ ...emptyDraft, ...restoredEditor?.draft })
const reminderState = computed(() => todoReminderState(editing.value, draft.due, draft.reminder))
let createAttempt = restoredEditor?.createAttempt

watch(accountId, () => {
  closeEditor()
  pendingStatusId.value = ''
  pendingDelete.value = null
}, { flush: 'sync' })

onMounted(() => window.addEventListener(TODO_BEFORE_TENANT_RELOAD, stashSwitchState))
onBeforeUnmount(() => window.removeEventListener(TODO_BEFORE_TENANT_RELOAD, stashSwitchState))

function consumeSwitchState(): SwitchState | undefined {
  try {
    const raw = sessionStorage.getItem(switchStateKey)
    if (!raw) return
    // 快照只供切换空间后的一次重载使用；账号不一致时也要移除。
    sessionStorage.removeItem(switchStateKey)
    const saved = JSON.parse(raw) as SwitchState | null
    if (accountId.value && saved?.accountId === accountId.value) return saved
  } catch {
    return undefined
  }
}

function stashSwitchState() {
  if (!accountId.value) return
  const state: SwitchState = {
    accountId: accountId.value,
    view: view.value,
    pendingDelete: pendingDelete.value,
    editor: editorVisible.value ? {
      editing: editing.value, draft, error: editorError.value, blocked: editorBlocked.value,
      reminderClearedByDue: reminderClearedByDue.value, createAttempt,
    } : undefined,
  }
  try {
    sessionStorage.setItem(switchStateKey, JSON.stringify(state))
  } catch {
    return
  }
}

function formatDueDate(value: string) {
  const date = new Date(`${value}T00:00:00Z`)
  return Number.isFinite(date.valueOf())
    ? new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeZone: 'UTC' }).format(date) : value
}

function formatReminder(value: string) {
  const date = new Date(value)
  return Number.isFinite(date.valueOf())
    ? new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short', timeZone: timezone }).format(date) : value
}

function errorMessage(error: unknown, fallback: string) {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function dismissLink() {
  const query = { ...route.query }
  delete query.todoId
  void router.replace({ name: 'todoList', query })
}

function openEditor(todo: Todo | null = null) {
  editing.value = todo
  Object.assign(draft, {
    title: todo?.title ?? '', notes: todo?.notes ?? '', due: todo?.due_date ?? '', reminder: toLocalReminder(todo?.remind_at),
    remindViaIM: todo?.remind_via_im ?? false,
  })
  editorError.value = ''
  editorBlocked.value = false
  reminderClearedByDue.value = false
  createAttempt = undefined
  editorVisible.value = true
}

function closeEditor() {
  editorVisible.value = false
  editing.value = null
  Object.assign(draft, emptyDraft)
  editorError.value = ''
  editorBlocked.value = false
  createAttempt = undefined
}

function updateDue(value: string) {
  draft.due = value
  // 仅撤销由截止日期变动自动执行的清除，不覆盖用户手动修改过的提醒。
  if (reminderClearedByDue.value && value === (editing.value?.due_date ?? '')) {
    draft.reminder = toLocalReminder(editing.value?.remind_at)
    reminderClearedByDue.value = false
  } else if (reminderState.value.clearsOldReminder && reminderState.value.unchanged) {
    draft.reminder = ''
    reminderClearedByDue.value = true
  }
}

function save() {
  if (!draft.title.trim() || writing.value || editorBlocked.value) return
  editorError.value = ''
  const todo = editing.value
  const fields: TodoFields = { title: draft.title.trim(), notes: draft.notes, due_date: draft.due }
  const { completed, unchanged, clearsOldReminder, cannotEnableIM } = reminderState.value
  if (!completed) {
    const reminder = clearsOldReminder ? '' : draft.reminder
    if (!unchanged || clearsOldReminder) {
      if (reminder) {
        const date = new Date(reminder)
        if (!Number.isFinite(date.valueOf()) || toLocalReminder(date.toISOString()) !== reminder) {
          editorError.value = t('todos.invalidReminder')
          return
        }
        fields.remind_at = date.toISOString()
      } else {
        fields.remind_at = ''
      }
    }
    const remindViaIM = !!reminder && !cannotEnableIM && draft.remindViaIM
    if (remindViaIM !== (todo?.remind_via_im ?? false)) fields.remind_via_im = remindViaIM
  }
  const onError = (error: unknown) => {
    const status = todoErrorStatus(error)
    editorBlocked.value = status === 409 || status === 404
    editorError.value = status === 409 ? t('todos.editConflict') : status === 404 ? t('todos.notFound')
      : errorMessage(error, t('common.operationFailed'))
  }
  if (todo) {
    void write(
      (signal, expectedUserId) => todoApi.update(todo.id, { ...fields, revision: todo.revision }, signal, expectedUserId),
      closeEditor,
      onError,
      todo.id,
    )
  } else {
    const payload = JSON.stringify(fields)
    if (createAttempt?.payload !== payload) createAttempt = { payload, key: generateRandomString(24) }
    const key = createAttempt.key
    const expectedTenantId = fields.remind_via_im ? auth.effectiveTenantId ?? undefined : undefined
    void write(
      (signal, expectedUserId) => todoApi.create(
        { ...fields, idempotency_key: key }, signal, expectedUserId, expectedTenantId,
      ),
      closeEditor,
      onError,
    )
  }
}

function statusLabel(todo: Todo) {
  return todo.status === 'completed' ? t('todos.reopen') : t('todos.complete')
}

async function toggleStatus(todo: Todo) {
  if (writing.value || !accountId.value) return
  const status = todo.status === 'completed' ? 'pending' : 'completed'
  pendingStatusId.value = todo.id
  const reset = () => { pendingStatusId.value = '' }
  await write((signal, expectedUserId) => todoApi.update(todo.id, { revision: todo.revision, status }, signal, expectedUserId), reset, error => {
    reset()
    const status = todoErrorStatus(error)
    MessagePlugin.error(status === 409 ? t('todos.statusConflict') : status === 404 ? t('todos.notFound')
      : errorMessage(error, t('common.operationFailed')))
  }, todo.id)
}

function confirmDelete(todo: Todo) {
  if (!accountId.value || writing.value) return
  pendingDelete.value = { todo, expectedUserId: accountId.value }
}

async function removeTodo() {
  const pending = pendingDelete.value
  if (!pending || writing.value) return
  pendingDelete.value = null
  const { todo, expectedUserId } = pending
  if (expectedUserId !== accountId.value) return
  await write(signal => deleteTodo(todo.id, todo.revision, signal, expectedUserId),
    () => {}, error => {
      const status = todoErrorStatus(error)
      MessagePlugin.error(status === 409 ? t('todos.editConflict') : status === 404 ? t('todos.notFound')
        : errorMessage(error, t('common.operationFailed')))
    }, todo.id)
}
</script>

<style scoped lang="less">
@import (reference) '@/components/css/resource-card.less';

.todo-page {
  .resource-list-content();
  color: var(--td-text-color-primary);
}

.todo-header {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;

  h2 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    font-size: var(--app-text-4xl);
    font-weight: 600;
    line-height: 32px;
  }
}

.todo-views {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  border-bottom: 1px solid var(--td-component-stroke);
  padding-bottom: 8px;
}

.todo-content {
  .resource-list-main();
}

.todo-link__heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  color: var(--td-text-color-secondary);
  margin-bottom: 8px;
}

.todo-list {
  display: grid;
  gap: 8px;
  padding: 0;
  margin: 0;
  list-style: none;
}

.todo-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 12px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);

  &--linked { border-color: var(--td-brand-color); }
  &--completed h3 { text-decoration: line-through; }

  h3 {
    margin: 0;
    font-size: var(--app-text-md);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
}

.todo-row__copy { flex: 1; min-width: 0; }
.todo-row__notes {
  margin: 4px 0 0;
  color: var(--td-text-color-secondary);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
  overflow: hidden;
}

.todo-row__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin-top: 8px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  span { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 4px; }
}

.todo-row__actions, .todo-form__actions { display: flex; flex-wrap: wrap; gap: 8px; justify-content: flex-end; }
.todo-state { padding: 18px 0; text-align: center; color: var(--td-text-color-secondary); overflow-wrap: anywhere; }
.todo-state--empty { padding-top: 48px; }
.todo-state p { margin: 0 0 12px; }

.todo-form {
  display: grid;
  gap: 16px;
  label { display: grid; gap: 6px; min-width: 0; }
}

.todo-form__dates { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.todo-form__hint { margin: 0; color: var(--td-text-color-secondary); }
.todo-form__error { margin: 0; color: var(--td-error-color); overflow-wrap: anywhere; }

.todo-field {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  min-height: 36px;
  padding: 6px 10px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-specialcomponent);
  color: var(--td-text-color-primary);
  font: inherit;

  &:focus-visible { outline: 2px solid var(--td-brand-color); outline-offset: 1px; }
  &:disabled { background: var(--td-bg-color-component-disabled); }
}

textarea.todo-field { resize: vertical; }

@media (max-width: 600px) {
  .todo-row { flex-direction: column; }
  .todo-row__copy, .todo-row__actions { width: 100%; }
  .todo-form__dates { grid-template-columns: minmax(0, 1fr); }
  .todo-header .t-button, .todo-views .t-button, .todo-row__actions .t-button,
  .todo-form__actions .t-button, .todo-field { min-height: 44px; }
  .todo-field { font-size: 16px; }
}
</style>
