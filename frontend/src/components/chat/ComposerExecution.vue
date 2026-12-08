<template>
  <div class="composer-execution">
    <div class="composer-execution__row">
      <t-popup v-model:visible="open" trigger="click" placement="top-left" destroy-on-close
        :overlay-inner-style="{ padding: '4px', borderRadius: 'var(--app-radius-lg)' }">
        <button ref="targetTrigger" type="button" class="composer-execution__trigger" :class="{ 'is-work': modelValue !== 'ordinary' }"
          :aria-label="`${t('projects.execution.label')}: ${targetLabel}`" :aria-expanded="open" :disabled="submitting || disabled"
          @keydown.esc="closeTargets">
          <t-icon :name="modelValue === 'ordinary' ? 'chat' : 'laptop'" />
          <span>{{ targetLabel }}</span>
          <t-icon name="chevron-right" />
        </button>
        <template #content>
          <div class="composer-execution__menu" :class="{ 'is-desktop': isDesktop }" role="group"
            :aria-label="t('projects.execution.label')" @keydown.esc.stop="closeTargets">
            <button type="button" :aria-pressed="modelValue === 'ordinary'" @click="chooseTarget('ordinary')">
              <t-icon name="chat" /><span>{{ t('projects.execution.ordinary') }}</span>
              <t-icon v-if="modelValue === 'ordinary'" name="check" />
            </button>
            <button v-if="isDesktop" type="button" :aria-pressed="modelValue === 'local'" @click="chooseTarget('local')">
              <t-icon name="laptop" /><span class="composer-execution__work-label">{{ t('projects.execution.workLabel') }}<i aria-hidden="true" />{{ t('projects.local') }}</span>
              <t-icon v-if="modelValue === 'local'" name="check" />
            </button>
            <button type="button" :aria-pressed="modelValue === 'cloud'" @click="chooseTarget('cloud')">
              <t-icon name="laptop" /><span class="composer-execution__work-label">{{ t('projects.execution.workLabel') }}<i aria-hidden="true" />{{ t('projects.execution.cloud') }}</span>
              <t-icon v-if="modelValue === 'cloud'" name="check" />
            </button>
            <template v-if="!isDesktop && canUseLocal">
              <button v-for="device in devices" :key="device.id" type="button"
                :aria-pressed="modelValue === 'local' && selectedDeviceId === device.id" @click="chooseTarget('local', device.id)">
                <t-icon name="laptop" /><span class="composer-execution__work-label">{{ t('projects.execution.workLabel') }}<i aria-hidden="true" />{{ device.name }}</span>
                <t-icon v-if="modelValue === 'local' && selectedDeviceId === device.id" name="check" />
              </button>
              <button v-if="deviceListFailed" type="button" @click="refresh()">{{ t('projects.retry') }}</button>
              <p v-else-if="!loading && !devices.length" class="composer-execution__hint" role="status">{{ t('projects.execution.noOnlineDevices') }}</p>
            </template>
          </div>
        </template>
      </t-popup>
      <slot />
    </div>

    <div v-if="modelValue === 'cloud'" class="composer-execution__target">
      <slot name="cloud" />
    </div>
    <div v-else-if="modelValue === 'local'" class="composer-execution__target">
      <p v-if="!canUseLocal" class="composer-execution__hint">{{ t('projects.execution.localUnavailable') }}</p>
      <template v-else>
        <div v-if="isDesktop || !canSubmit" class="composer-execution__row">
          <t-button size="small" variant="text" :loading="loading" :disabled="submitting" @click="refresh()">
            {{ t('projects.refreshDevices') }}
          </t-button>
        </div>

        <p v-if="failed || deviceListFailed" class="composer-execution__hint" role="alert">{{ t('projects.loadFailed') }}</p>
        <p v-else-if="!loading && isDesktop && !thisDeviceId" class="composer-execution__hint" role="status">
          {{ t(`projects.execution.connection.${thisDeviceStatus}`) }}
        </p>
        <p v-else-if="!loading && !isDesktop && selectedDeviceId && !selectedDevice?.online" class="composer-execution__hint" role="status">{{ t('projects.offline') }}</p>
        <p v-else-if="!loading && !projectId" class="composer-execution__hint">{{ t('projects.execution.selectLocalProject') }}</p>
        <p v-else-if="!loading && !binding" class="composer-execution__hint">{{ t('projects.execution.folderRequired') }}</p>
        <p v-else-if="!loading && isDesktop && binding && binding.device_id !== thisDeviceId" class="composer-execution__hint">
          {{ t('projects.execution.otherComputerProject', { name: binding.device_name }) }}
        </p>
        <p v-else-if="!loading && binding && !binding.online" class="composer-execution__hint" role="status">
          {{ binding.device_name }}: {{ t('projects.offline') }}
        </p>
        <p v-else-if="!loading && selectedDeviceId && !canSubmit" class="composer-execution__hint">
          {{ t('projects.execution.useBoundDevice', { name: binding?.device_name }) }}
        </p>

        <form v-if="canSubmit" class="composer-execution__row" @submit.prevent="submit">
          <select v-model="operation" :aria-label="t('projects.execution.operation')" :disabled="submitting">
            <option value="list">{{ t('projects.execution.list') }}</option>
            <option value="read">{{ t('projects.localRead.read') }}</option>
          </select>
          <input v-model="path" class="composer-execution__path" :aria-label="pathLabel" :placeholder="pathLabel"
            :disabled="submitting" maxlength="255" />
          <t-button size="small" theme="primary" type="submit" :disabled="!task || submitting || disabled">
            {{ t('projects.execution.runTask') }}
          </t-button>
        </form>
        <p v-if="error || initialLocalTask" class="composer-execution__hint" role="alert">{{ t('projects.localRead.requestFailed') }}</p>
        <p v-if="canSubmit" class="composer-execution__hint">{{ t('projects.execution.readOnly') }}</p>
      </template>
    </div>

  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SessionExecutionTarget } from '@/api/chat'
import { listDesktopDevices, type DesktopDevice } from '@/api/devices'
import {
  getLocalProjectBinding,
  type LocalProjectBinding,
  type LocalProjectOperation,
  type LocalProjectTask,
} from '@/api/local-projects'
import { useAuthStore } from '@/stores/auth'
import { localProjectTask, onlineDesktopDevices } from '@/utils/composerExecution'
import { desktopCloudConfig, desktopDeviceBridge, type DesktopDeviceStatus } from '@/utils/desktop-cloud'

const props = defineProps<{
  modelValue: SessionExecutionTarget
  /** 网页端记住用户选中的设备；桌面端始终以本机状态为准。 */
  deviceId?: string
  projectId?: string
  /** 新会话首个任务提交失败时，恢复输入而不是自动重发。 */
  initialLocalTask?: LocalProjectTask
  disabled?: boolean
  /** 由所属页面确定会话；返回 false 时保留路径供用户重试。 */
  submitLocalTask: (task: LocalProjectTask) => Promise<boolean>
}>()
const emit = defineEmits<{
  'target-change': [mode: SessionExecutionTarget, deviceId: string]
  busy: [value: boolean]
}>()
const { t } = useI18n()
const auth = useAuthStore()
const isDesktop = desktopCloudConfig()?.localFiles === true
const scope = computed(() => {
  const expectedUserId = auth.user?.id
  if (!expectedUserId) return
  const expectedTenantId = auth.effectiveTenantId
  if (expectedTenantId) return { expectedUserId, expectedTenantId }
})
// 只控制界面入口；请求仍携带账号和空间范围，由 API 校验操作权限。
const canUseLocal = computed(() => Boolean(scope.value && !auth.isLiteMode && auth.hasRole('contributor')))

const open = ref(false)
const targetTrigger = ref<HTMLButtonElement | null>(null)
const loading = ref(false)
const failed = ref(false)
const deviceListFailed = ref(false)
let controller: AbortController | undefined

const accountDevices = ref<DesktopDevice[]>([])
const devices = computed(() => onlineDesktopDevices(accountDevices.value))
const binding = ref<LocalProjectBinding | null>(null)
const selectedDeviceId = computed(() => props.deviceId || binding.value?.device_id || '')
const selectedDevice = computed(() => devices.value.find(device => device.id === selectedDeviceId.value))
const selectedDeviceName = computed(() => {
  const name = accountDevices.value.find(device => device.id === selectedDeviceId.value)?.name
  return name || (binding.value?.device_id === selectedDeviceId.value ? binding.value?.device_name : '')
})
const thisDeviceId = ref('')
const thisDeviceStatus = ref<Exclude<DesktopDeviceStatus, 'online'>>('connecting')
const targetDeviceId = computed(() => isDesktop ? thisDeviceId.value : selectedDeviceId.value)
const targetLabel = computed(() => {
  if (props.modelValue !== 'local') return t(`projects.execution.${props.modelValue}`)
  return isDesktop ? t('projects.local') : selectedDeviceName.value || t('projects.execution.selectComputer')
})

const operation = ref<LocalProjectOperation>('list')
const path = ref('')
const submitting = ref(false)
const error = ref(false)

const canSubmit = computed(() => {
  if (props.modelValue !== 'local' || loading.value || failed.value || deviceListFailed.value) return false
  if (!isDesktop && !selectedDevice.value) return false

  // 选中设备不等于已授权目录；项目必须绑定到本次实际执行的在线设备。
  return Boolean(binding.value?.online && binding.value.device_id === targetDeviceId.value)
})
const task = computed(() => {
  if (canSubmit.value) return localProjectTask(operation.value, path.value, targetDeviceId.value)
})
const pathLabel = computed(() => t(operation.value === 'list' ? 'projects.execution.listPath' : 'projects.localRead.path'))

function closeTargets() {
  open.value = false
  targetTrigger.value?.focus()
}

function chooseTarget(mode: SessionExecutionTarget, id = '') {
  if (submitting.value || props.disabled) return
  if (mode === 'local' && !isDesktop && !devices.value.some(item => item.id === id)) return

  closeTargets()
  emit('target-change', mode, mode === 'local' && !isDesktop ? id : '')
}

/** 桌面只查询本机；网页可在菜单打开时预取设备，只有本地模式才查询项目绑定。 */
async function refresh() {
  controller?.abort()
  const requestScope = scope.value
  const isLocal = props.modelValue === 'local'
  if (!requestScope || !canUseLocal.value || (!isLocal && (isDesktop || !open.value))) return

  controller = new AbortController()
  const request = { ...requestScope, signal: controller.signal }
  failed.value = false
  deviceListFailed.value = false
  loading.value = true

  try {
    if (isDesktop) {
      const device = await desktopDeviceBridge()?.GetCloudDeviceStatus?.(
        request.expectedUserId,
        String(request.expectedTenantId),
      )
      // 原生调用不能取消，只能丢弃已切换账号或项目后的结果。
      if (request.signal.aborted) return

      thisDeviceStatus.value = device?.status === 'online' ? 'failed' : (device?.status ?? 'connecting')
      const id = device?.status === 'online' ? device.id : ''
      thisDeviceId.value = id ?? ''

      const response = id && props.projectId ? await getLocalProjectBinding(props.projectId, request) : null
      if (!request.signal.aborted) binding.value = response?.data ?? null
      return
    }

    // 区分没有查询绑定 (null) 和查询失败 (undefined)，避免把错误当成未授权。
    const [devicesResponse, bindingResponse] = await Promise.all([
      listDesktopDevices(request).catch(() => null),
      isLocal && props.projectId
        ? getLocalProjectBinding(props.projectId, request).catch(() => undefined)
        : null,
    ])
    if (request.signal.aborted) return

    deviceListFailed.value = devicesResponse === null
    accountDevices.value = devicesResponse?.data ?? []
    if (isLocal) {
      failed.value = bindingResponse === undefined
      binding.value = bindingResponse?.data ?? null
    }
  } catch {
    if (!request.signal.aborted) {
      failed.value = true
      accountDevices.value = []
      binding.value = null
    }
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

async function submit() {
  const request = task.value
  if (!request || submitting.value || props.disabled) return

  submitting.value = true
  emit('busy', true)
  error.value = false

  try {
    if (await props.submitLocalTask(request)) path.value = ''
    else error.value = true
  } catch {
    error.value = true
  } finally {
    submitting.value = false
    emit('busy', false)
  }
}

// 不跨账号或空间保留设备列表和手工输入的路径。
watch(scope, () => {
  accountDevices.value = []
  path.value = ''
  operation.value = 'list'
}, { flush: 'sync' })

watch(() => [props.projectId, props.initialLocalTask] as const, ([, draft]) => {
  operation.value = draft?.operation ?? 'list'
  path.value = draft?.path ?? ''
}, { immediate: true })
watch(open, visible => {
  if (visible && !isDesktop) void refresh()
})

// 切换范围、模式或项目时同步清除旧绑定，再发起新查询。
watch([scope, canUseLocal, () => props.modelValue, () => props.projectId], (_, __, onCleanup) => {
  binding.value = null
  thisDeviceId.value = ''
  loading.value = false
  failed.value = false
  error.value = false
  void refresh()
  onCleanup(() => controller?.abort())
}, { immediate: true, flush: 'sync' })
</script>

<style scoped>
.composer-execution { display: grid; gap: 6px; margin-bottom: 8px; }
.composer-execution__row { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 8px; min-width: 0; }
.composer-execution__trigger, .composer-execution__menu button {
  display: flex;
  align-items: center;
  gap: 8px;
  border: 0;
  border-radius: 6px;
  color: var(--td-text-color-primary);
  background: transparent;
  font: inherit;
  cursor: pointer;
}
.composer-execution__trigger { padding: 6px 10px; max-width: min(220px, 65vw); background: var(--td-bg-color-secondarycontainer); }
.composer-execution__trigger.is-work { color: var(--td-brand-color); background: var(--td-brand-color-light); }
.composer-execution__trigger span, .composer-execution__menu button span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.composer-execution__trigger:disabled { cursor: not-allowed; opacity: 0.55; }
.composer-execution__menu { width: min(290px, calc(100vw - 36px)); max-height: min(310px, 44vh); overflow: auto; }
.composer-execution__menu.is-desktop { width: min(232px, calc(100vw - 36px)); }
.composer-execution__menu button { min-height: 40px; width: 100%; text-align: start; padding: 6px 10px; }
.composer-execution__menu button span { flex: 1; }
.composer-execution__work-label i { display: inline-block; width: 6px; height: 6px; margin: 0 6px 2px; border-radius: 50%; background: #477efe; }
.composer-execution__menu button:hover, .composer-execution__menu button[aria-pressed='true'] { background: var(--td-bg-color-secondarycontainer); }
.composer-execution__menu p { padding: 8px 10px; white-space: normal; }
.composer-execution select, .composer-execution input {
  max-width: 100%;
  min-height: 30px;
  padding: 4px 8px;
  box-sizing: border-box;
  border: 1px solid var(--td-component-stroke);
  border-radius: 6px;
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font: inherit;
  font-size: 13px;
}
.composer-execution select { min-width: 0; text-overflow: ellipsis; }
.composer-execution__target {
  display: grid;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: 8px;
  background: var(--td-bg-color-container);
}
.composer-execution__hint { color: var(--td-text-color-secondary); font-size: 12px; margin: 0; }
.composer-execution__path { flex: 1 1 180px; min-width: 0; }
@media (max-width: 640px) {
  .composer-execution__trigger, .composer-execution__menu button { min-height: 44px; }
  .composer-execution select, .composer-execution input { min-height: 36px; }
  .composer-execution input { font-size: 16px; }
}
</style>
