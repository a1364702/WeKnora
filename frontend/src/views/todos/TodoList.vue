<template>
  <main class="todo-page">
    <header class="todo-header" style="--wails-draggable: drag">
      <h2><t-icon name="task" size="24px" aria-hidden="true" />{{ t('todos.title') }}</h2>
      <t-button theme="primary" :disabled="writing || !context" style="--wails-draggable: no-drag" @click="openEditor()">
        <template #icon><t-icon name="add" /></template>
        {{ t('todos.add') }}
      </t-button>
    </header>

    <TodoFeishuPairing v-if="context" :key="context" />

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
        <div v-if="linkedLoading" class="todo-state" role="status">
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
              <span v-if="todo.remind_at"><t-icon name="notification" aria-hidden="true" />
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
            <input v-model="draft.due" class="todo-field" type="date" :disabled="writing" />
          </label>
          <label>{{ t('todos.reminder') }}
            <input v-model="draft.reminder" class="todo-field" type="datetime-local" :disabled="writing" />
          </label>
        </div>
        <p v-if="editorError" class="todo-form__error" role="alert">{{ editorError }}</p>
        <div class="todo-form__actions">
          <t-button variant="outline" theme="default" :disabled="writing" @click="closeEditor">{{ t('common.cancel') }}</t-button>
          <t-button theme="primary" type="submit" :loading="writing" :disabled="!draft.title.trim() || editorConflict">
            {{ t('common.save') }}
          </t-button>
        </div>
      </form>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import { todoApi, type Todo, type TodoFields, type TodoView } from '@/api/todos'
import { useAuthStore } from '@/stores/auth'
import { generateRandomString } from '@/utils'
import TodoFeishuPairing from './TodoFeishuPairing.vue'
import { toLocalReminder, todoErrorStatus, useTodoPage } from './useTodoPage'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const context = computed(() => (route.name === 'todoList' && auth.isLoggedIn && auth.effectiveTenantId)
  ? `${auth.currentUserId}:${auth.effectiveTenantId}` : '')
const routeTodoId = computed(() => typeof route.query.todoId === 'string' ? route.query.todoId : '')
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const {
  view, todos, loading, hasMore, listError, linkedId, linkedTodo, linkedLoading, linkedError, writing,
  load, loadLinked, selectView, write,
} = useTodoPage(context, routeTodoId, timezone, todoApi)

const views = computed<{ value: TodoView; label: string; empty: string }[]>(() => [
  { value: 'inbox', label: t('todos.inbox'), empty: t('todos.emptyInbox') },
  { value: 'today', label: t('todos.today'), empty: t('todos.emptyToday') },
  { value: 'upcoming', label: t('todos.upcoming'), empty: t('todos.emptyUpcoming') },
  { value: 'completed', label: t('todos.completed'), empty: t('todos.emptyCompleted') },
])
const currentView = computed(() => views.value.find(option => option.value === view.value)!)
const visibleTodos = computed(() => {
  const linked = linkedTodo.value
  return linked ? [linked, ...todos.value.filter(todo => todo.id !== linked.id)] : todos.value
})

const editorVisible = ref(false)
const editing = ref<Todo | null>(null)
const editorTitle = computed(() => editing.value ? t('todos.edit') : t('todos.add'))
const editorError = ref('')
const editorConflict = ref(false)
const pendingStatusId = ref('')
const draft = reactive({ title: '', notes: '', due: '', reminder: '' })
let createAttempt: { payload: string; key: string } | undefined

watch(context, () => {
  closeEditor()
  pendingStatusId.value = ''
}, { flush: 'sync' })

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
  })
  editorError.value = ''
  editorConflict.value = false
  createAttempt = undefined
  editorVisible.value = true
}

function closeEditor() {
  editorVisible.value = false
  editing.value = null
  Object.assign(draft, { title: '', notes: '', due: '', reminder: '' })
  editorError.value = ''
  editorConflict.value = false
  createAttempt = undefined
}

function save() {
  if (!draft.title.trim() || writing.value || editorConflict.value) return
  editorError.value = ''
  const todo = editing.value
  const fields: TodoFields = { title: draft.title.trim(), notes: draft.notes, due_date: draft.due }
  if (draft.reminder !== toLocalReminder(todo?.remind_at)) {
    if (draft.reminder) {
      const date = new Date(draft.reminder)
      if (!Number.isFinite(date.valueOf()) || toLocalReminder(date.toISOString()) !== draft.reminder) {
        editorError.value = t('todos.invalidReminder')
        return
      }
      fields.remind_at = date.toISOString()
    } else {
      fields.remind_at = ''
    }
  }
  const onError = (error: unknown) => {
    editorConflict.value = todoErrorStatus(error) === 409
    editorError.value = editorConflict.value ? t('todos.editConflict') : errorMessage(error, t('common.operationFailed'))
  }
  if (todo) {
    void write(signal => todoApi.update(todo.id, { ...fields, revision: todo.revision }, signal), closeEditor, onError, todo.id)
  } else {
    const payload = JSON.stringify(fields)
    if (createAttempt?.payload !== payload) createAttempt = { payload, key: generateRandomString(24) }
    const key = createAttempt.key
    void write(signal => todoApi.create({ ...fields, idempotency_key: key }, signal), closeEditor, onError)
  }
}

function statusLabel(todo: Todo) {
  return todo.status === 'completed' ? t('todos.reopen') : t('todos.complete')
}

async function toggleStatus(todo: Todo) {
  if (writing.value || !context.value) return
  const status = todo.status === 'completed' ? 'pending' : 'completed'
  pendingStatusId.value = todo.id
  const reset = () => { pendingStatusId.value = '' }
  await write(signal => todoApi.update(todo.id, { revision: todo.revision, status }, signal), reset, error => {
    reset()
    MessagePlugin.error(todoErrorStatus(error) === 409 ? t('todos.statusConflict') : errorMessage(error, t('common.operationFailed')))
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
