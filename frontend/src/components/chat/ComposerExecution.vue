<template>
  <div class="composer-execution">
    <div class="composer-execution__row">
      <t-popup v-model:visible="open" trigger="click" placement="top-left" destroy-on-close
        :overlay-inner-style="{ padding: '4px', borderRadius: 'var(--app-radius-lg)' }">
        <button ref="targetTrigger" type="button" class="composer-execution__trigger" :class="{ 'is-work': modelValue !== 'ordinary' }"
          :aria-label="`${t('projects.execution.label')}: ${targetLabel}`" :aria-expanded="open" :disabled="disabled"
          @keydown.esc="closeTargets">
          <t-icon :name="modelValue === 'ordinary' ? 'chat' : modelValue === 'cloud' ? 'cloud' : 'laptop'" />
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
            <button v-if="isDesktop && desktop?.localFiles && canUseDevices" type="button" :aria-pressed="modelValue === 'local'" @click="chooseTarget('local')">
              <t-icon name="laptop" /><span class="composer-execution__work-label">{{ t('projects.execution.workLabel') }}<i aria-hidden="true" />{{ t('projects.local') }}</span>
              <small v-if="currentDeviceError === 'projects.execution.deviceOffline'">{{ t('projects.offline') }}</small>
              <t-icon v-if="modelValue === 'local'" name="check" />
            </button>
            <template v-if="canUseDevices">
              <button v-for="device in devices" :key="device.id" type="button"
                :aria-pressed="modelValue === device.execution_kind && selectedDeviceId === device.id"
                @click="chooseTarget(device.execution_kind, device.id)">
                <t-icon :name="device.execution_kind === 'cloud' ? 'cloud' : 'laptop'" />
                <span class="composer-execution__work-label">{{ t(device.execution_kind === 'cloud' ? 'projects.execution.cloud' : 'projects.execution.workLabel') }}<i aria-hidden="true" />{{ device.name }}</span>
                <small v-if="!device.execution_online">{{ t('projects.offline') }}</small>
                <t-icon v-if="modelValue === device.execution_kind && selectedDeviceId === device.id" name="check" />
              </button>
              <button v-if="deviceListFailed" type="button" @click="refresh()">{{ t('projects.retry') }}</button>
              <p v-else-if="!loading && !devices.length && !desktop?.localFiles" class="composer-execution__hint" role="status">{{ t('projects.execution.noDevices') }}</p>
            </template>
          </div>
        </template>
      </t-popup>
      <slot />
    </div>

    <p v-if="selectedError" class="composer-execution__hint" role="status">{{ t(selectedError) }}</p>
    <p v-else-if="modelValue !== 'ordinary'" class="composer-execution__hint">{{ t('projects.execution.deviceModel') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SessionExecutionTarget } from '@/api/chat'
import { listDesktopDevices, type DesktopDevice } from '@/api/devices'
import { useAuthStore } from '@/stores/auth'
import { executionDevices, executionDeviceError, resolveCurrentExecutionDevice } from '@/utils/composerExecution'
import { desktopCloudConfig } from '@/utils/desktop-cloud'

const props = defineProps<{
  modelValue: SessionExecutionTarget
  deviceId?: string
  disabled?: boolean
}>()
const emit = defineEmits<{
  'target-change': [mode: SessionExecutionTarget, deviceId: string]
}>()
const { t } = useI18n()
const auth = useAuthStore()
const desktop = desktopCloudConfig()
const isDesktop = Boolean(desktop)
const scope = computed(() => {
  const expectedUserId = auth.user?.id
  if (!expectedUserId) return
  const expectedTenantId = auth.effectiveTenantId
  if (expectedTenantId) return { expectedUserId, expectedTenantId }
})
// 只控制界面入口；请求仍携带账号和空间范围，由 API 校验操作权限。
const canUseDevices = computed(() => Boolean(scope.value && !auth.isLiteMode && auth.hasRole('contributor')))

const open = ref(false)
const targetTrigger = ref<HTMLButtonElement | null>(null)
const loading = ref(false)
const deviceListFailed = ref(false)
const currentDeviceError = ref<string>()
let controller: AbortController | undefined

const accountDevices = ref<DesktopDevice[]>([])
const devices = computed(() => executionDevices(accountDevices.value).filter(device => !isDesktop || device.execution_kind === 'cloud'))
const selectedDeviceId = computed(() => props.deviceId || '')
const selectedDeviceName = computed(() => devices.value.find(device => device.id === selectedDeviceId.value && device.execution_kind === props.modelValue)?.name)
const targetLabel = computed(() => {
  if (props.modelValue === 'ordinary') return t('projects.execution.ordinary')
  if (props.modelValue === 'local' && isDesktop) return t('projects.local')
  return selectedDeviceName.value || t(props.modelValue === 'cloud' ? 'projects.execution.cloud' : 'projects.execution.selectComputer')
})
const selectedError = computed(() => {
  const mode = props.modelValue
  if (mode === 'ordinary') return
  if (!canUseDevices.value) return 'projects.execution.deviceMissing'
  if (deviceListFailed.value) return 'projects.execution.devicesFailed'
  if (mode === 'local' && isDesktop) return loading.value ? undefined : currentDeviceError.value
  if (!selectedDeviceId.value) return 'projects.execution.deviceMissing'
  if (!loading.value) return executionDeviceError(mode, selectedDeviceId.value, accountDevices.value)
})

function closeTargets() {
  open.value = false
  targetTrigger.value?.focus()
}

function chooseTarget(mode: SessionExecutionTarget | undefined, id = '') {
  if (props.disabled) return
  if (!mode) return
  if (mode !== 'ordinary') {
    if (!canUseDevices.value) return
    if (id ? !devices.value.some(item => item.id === id && item.execution_kind === mode)
      : !(mode === 'local' && desktop?.localFiles)) return
  }

  closeTargets()
  emit('target-change', mode, id)
}

async function refresh() {
  controller?.abort()
  const requestScope = scope.value
  if (!requestScope || !canUseDevices.value) return

  controller = new AbortController()
  const request = { ...requestScope, signal: controller.signal }
  deviceListFailed.value = false
  loading.value = true

  try {
    const [response, current] = await Promise.all([
      listDesktopDevices(request),
      isDesktop ? resolveCurrentExecutionDevice(requestScope) : undefined,
    ])
    if (request.signal.aborted) return
    accountDevices.value = response.data ?? []
    currentDeviceError.value = current?.ok
      ? executionDeviceError('local', current.id, accountDevices.value) : current?.error
  } catch {
    if (!request.signal.aborted) {
      deviceListFailed.value = true
      accountDevices.value = []
    }
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

watch([scope, canUseDevices], (_, __, onCleanup) => {
  accountDevices.value = []
  loading.value = false
  deviceListFailed.value = false
  currentDeviceError.value = undefined
  if (open.value || props.modelValue !== 'ordinary') void refresh()
  onCleanup(() => controller?.abort())
}, { immediate: true, flush: 'sync' })
watch(open, visible => {
  if (visible) void refresh()
})
watch(() => props.modelValue, mode => {
  if (mode !== 'ordinary') void refresh()
})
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
.composer-execution__hint { color: var(--td-text-color-secondary); font-size: 12px; margin: 0; }
@media (max-width: 640px) {
  .composer-execution__trigger, .composer-execution__menu button { min-height: 44px; }
}
</style>
