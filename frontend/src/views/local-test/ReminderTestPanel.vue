<template>
  <section class="reminder-test" :aria-label="t('localTest.reminder.title')">
    <div>
      <h3>{{ t('localTest.reminder.title') }}</h3>
      <p>{{ t('localTest.reminder.description') }}</p>
      <p>{{ t('localTest.reminder.bindingRequired') }}</p>
      <p role="status">
        <t-tag v-if="todo?.reminder_confirmed_at" theme="success" variant="light" size="small">
          {{ t('localTest.reminder.confirmed') }}
        </t-tag>
        <template v-else>{{ t(`localTest.reminder.${status}`) }}</template>
      </p>
      <p v-if="operationError || refreshError" class="reminder-test__error" role="alert">
        {{ t(operationError || refreshError) }}
      </p>
    </div>
    <div class="reminder-test__actions">
      <t-button v-if="savedId && !todo?.reminder_confirmed_at" variant="text" theme="default"
        :disabled="busy" :loading="refreshing" @click="refresh">
        {{ t('localTest.reminder.refresh') }}
      </t-button>
      <t-button v-if="todo" variant="outline" theme="default" :loading="busy" @click="stop">
        {{ t(todo.reminder_confirmed_at ? 'localTest.reminder.cleanup' : 'localTest.reminder.stop') }}
      </t-button>
      <t-button v-else-if="!savedId" variant="outline" :loading="busy" @click="start()">
        {{ t(pending ? 'localTest.reminder.recover' : 'localTest.reminder.send') }}
      </t-button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { deleteTodo, todoApi, type Todo, type TodoFields } from '@/api/todos'
import { generateRandomString } from '@/utils'
import { todoErrorStatus } from '@/views/todos/useTodoPage'

const { t } = useI18n()
const props = defineProps<{ userId: string; tenantId: number }>()
// 工具箱切换账号或空间时会重新挂载面板，旧实例只处理原作用域的测试。
const { userId, tenantId } = props
const storageKey = `weknora:reminder-test:${userId}:${tenantId}`
const pollInterval = 3000
const pollDuration = 11 * 60 * 1000
type CreateInput = TodoFields & { idempotency_key: string }
// 创建请求先落盘；响应丢失时重放同一载荷和幂等键，而不是再创建一条待办。
type TestRecord = { pending: CreateInput } | { id: string; pollUntil: number }

const record = ref<TestRecord | null>(null)
const active = computed(() => record.value && 'id' in record.value ? record.value : null)
const savedId = computed(() => active.value?.id ?? '')
const pending = computed(() => record.value && 'pending' in record.value ? record.value.pending : null)
const todo = ref<Todo | null>(null)
const busy = ref(false)
const refreshing = ref(false)
const paused = ref(false)
const operationError = ref('')
const refreshError = ref('')
const inactive = computed(() => todo.value?.status === 'completed' || todo.value?.remind_via_im === false)
const status = computed(() => {
  if (pending.value) return 'creationPending'
  if (!savedId.value) return 'idle'
  if (inactive.value) return 'inactive'
  if (paused.value) return 'pollingPaused'
  return todo.value?.reminder_sent_at ? 'triggered' : 'scheduled'
})
const scope = new AbortController()
let timer: ReturnType<typeof setTimeout> | undefined
let refreshVersion = 0

function warnFailure(stage: string, cause: unknown) {
  const status = todoErrorStatus(cause)
  // 只报告失败阶段和有效的 HTTP 状态码，不输出错误对象、存储内容或请求数据。
  console.warn('[ReminderTestPanel] 操作失败', {
    stage,
    status: typeof status === 'number' && Number.isInteger(status) && status >= 100 && status <= 599
      ? status
      : undefined,
  })
}

function loadRecord() {
  const raw = localStorage.getItem(storageKey)
  const next = raw ? JSON.parse(raw) as TestRecord : null
  if (raw && (!next || typeof next !== 'object' ||
    ('pending' in next ? typeof next.pending?.idempotency_key !== 'string' :
      typeof next.id !== 'string' || !next.id || !Number.isFinite(next.pollUntil)))) {
    throw new Error('Invalid reminder test record')
  }
  record.value = next
}

function saveRecord(next: TestRecord | null) {
  if (next) localStorage.setItem(storageKey, JSON.stringify(next))
  else localStorage.removeItem(storageKey)
  record.value = next
}

async function refresh() {
  const id = savedId.value
  if (scope.signal.aborted || !id || busy.value || refreshing.value) return
  clearTimeout(timer)
  const version = ++refreshVersion
  refreshing.value = true
  try {
    const next = await todoApi.detail(id, scope.signal, userId)
    if (scope.signal.aborted || version !== refreshVersion) return
    todo.value = next
    refreshError.value = ''
  } catch (cause) {
    if (scope.signal.aborted || version !== refreshVersion) return
    if (todoErrorStatus(cause) === 404) {
      clearTest()
    } else {
      if (!refreshError.value) warnFailure('refresh', cause)
      refreshError.value = 'localTest.reminder.refreshFailed'
    }
  } finally {
    if (!scope.signal.aborted && version === refreshVersion) {
      refreshing.value = false
      scheduleRefresh()
    }
  }
}

function scheduleRefresh() {
  clearTimeout(timer)
  const current = active.value
  if (scope.signal.aborted || !current || inactive.value || todo.value?.reminder_confirmed_at) return
  // 重新打开面板不会延长原来的轮询窗口；到期只停查状态，不会停止服务端提醒。
  const remaining = current.pollUntil - Date.now()
  paused.value = remaining <= 0
  if (paused.value) return
  timer = setTimeout(() => {
    if (Date.now() >= current.pollUntil) paused.value = true
    else void refresh()
  }, Math.min(remaining, pollInterval))
}

function clearTest() {
  try {
    saveRecord(null)
  } catch (cause) {
    warnFailure('clear-record', cause)
    operationError.value = 'localTest.reminder.storageFailed'
    return
  }
  todo.value = null
  paused.value = false
  operationError.value = ''
  refreshError.value = ''
}

async function start(recoverOnly = false) {
  if (busy.value || savedId.value || scope.signal.aborted) return
  operationError.value = ''
  let input: CreateInput
  try {
    loadRecord()
    if (savedId.value) {
      void refresh()
      return
    }
    if (pending.value) input = pending.value
    else if (recoverOnly) return
    else {
      input = {
        title: t('localTest.reminder.testTitle'),
        notes: t('localTest.reminder.testNotes'),
        remind_at: new Date().toISOString(),
        remind_via_im: true,
        idempotency_key: `local-test:${generateRandomString(24)}`,
      }
      saveRecord({ pending: input })
    }
  } catch (cause) {
    warnFailure('prepare-record', cause)
    operationError.value = 'localTest.reminder.storageFailed'
    return
  }
  busy.value = true
  let stage = 'create'
  try {
    const created = await todoApi.create(input, scope.signal, userId, tenantId)
    if (scope.signal.aborted) return
    stage = 'persist-created'
    saveRecord({ id: created.id, pollUntil: Date.now() + pollDuration })
    todo.value = created
  } catch (cause) {
    if (!scope.signal.aborted) {
      warnFailure(stage, cause)
      operationError.value = 'localTest.reminder.creationFailed'
    }
  } finally {
    busy.value = false
    scheduleRefresh()
  }
}

async function stop() {
  const current = todo.value
  if (!current || busy.value) return
  clearTimeout(timer)
  // 停止前使正在进行的读取失效，避免迟到的响应重新显示已删除的待办。
  refreshVersion++
  refreshing.value = false
  busy.value = true
  try {
    await deleteTodo(current.id, current.revision, scope.signal, userId)
    if (!scope.signal.aborted) clearTest()
  } catch (cause) {
    if (scope.signal.aborted) return
    if (todoErrorStatus(cause) === 404) {
      clearTest()
    } else {
      warnFailure('stop', cause)
      operationError.value = 'localTest.reminder.stopFailed'
    }
  } finally {
    busy.value = false
    if (!scope.signal.aborted && todo.value && operationError.value) void refresh()
  }
}

onMounted(() => { void start(true) })
onBeforeUnmount(() => {
  scope.abort()
  clearTimeout(timer)
})
</script>

<style scoped lang="less">
.reminder-test {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
  padding: 12px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);

  h3 { margin: 0; font-size: var(--app-text-md); }
  p { margin: 4px 0 0; color: var(--td-text-color-secondary); }
  .reminder-test__error { color: var(--td-error-color); }
}

.reminder-test__actions { flex: none; }
</style>
