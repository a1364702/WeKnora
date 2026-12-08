<template>
  <section class="project-devices">
    <p>{{ t('projects.devicesHint') }}</p>
    <div class="project-devices__row">
      <t-button v-if="auth.hasRole('contributor')" :loading="pairingBusy" @click="startPairing">{{ t('projects.pairDevice') }}</t-button>
      <t-button variant="outline" :loading="loading" @click="reload">{{ t('projects.refreshDevices') }}</t-button>
    </div>
    <div v-if="pairing" class="project-devices__code" aria-live="polite">
      <p>{{ t('projects.pairingCode', { time: formatExpiry(pairing.expires_at) }) }} <strong>{{ pairing.code }}</strong></p>
      <p>{{ t('projects.pairingCommand') }}</p>
      <code>&amp; '.\WeKnora Lite.exe' --server 'HTTPS_URL' --pair-device</code>
    </div>
    <p v-if="failed" role="alert">{{ t('projects.loadFailed') }}</p>
    <p v-else-if="!loading && !activeDevices.length">{{ t('projects.noDevices') }}</p>
    <ul v-else>
      <li v-for="device in activeDevices" :key="device.id" class="project-devices__row">
        <div class="project-devices__identity">
          <strong>{{ device.name }}</strong>
          <span>{{ device.online ? t('projects.online') : t('projects.offline') }}</span>
        </div>
        <t-popconfirm :content="t('projects.revokeDeviceConfirm', { name: device.name })" @confirm="revoke(device.id)">
          <t-button theme="danger" variant="text" size="small" :disabled="Boolean(revoking)" :loading="revoking === device.id">
            {{ t('projects.revokeDevice') }}
          </t-button>
        </t-popconfirm>
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { createDevicePairing, listDesktopDevices, revokeDesktopDevice, type DesktopDevice, type DevicePairing } from '@/api/devices'
import type { ProjectRequestScope } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ scope: ProjectRequestScope }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
const devices = ref<DesktopDevice[]>([])
const pairing = ref<DevicePairing>()
const pairingBusy = ref(false)
const loading = ref(false)
const failed = ref(false)
const revoking = ref('')
const controller = new AbortController()
const scope = { ...props.scope, signal: controller.signal }
const activeDevices = computed(() => devices.value.filter(device => !device.revoked_at))
let listRequest = 0

const formatExpiry = (value: string) => new Date(value).toLocaleTimeString(locale.value, { hour: '2-digit', minute: '2-digit' })

async function reload() {
  const request = ++listRequest
  loading.value = true
  failed.value = false
  try {
    const response = await listDesktopDevices(scope)
    if (!scope.signal.aborted && request === listRequest) devices.value = response.data
  } catch {
    if (!scope.signal.aborted && request === listRequest) failed.value = true
  } finally {
    if (request === listRequest) loading.value = false
  }
}

async function startPairing() {
  if (pairingBusy.value) return
  pairingBusy.value = true
  pairing.value = undefined
  try {
    const response = await createDevicePairing(scope)
    if (!scope.signal.aborted) pairing.value = response.data
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.pairingFailed'))
  } finally {
    pairingBusy.value = false
  }
}

async function revoke(id: string) {
  if (revoking.value) return
  revoking.value = id
  try {
    await revokeDesktopDevice(id, scope)
    if (!scope.signal.aborted) {
      devices.value = devices.value.filter(device => device.id !== id)
      await reload()
    }
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.revokeFailed'))
  } finally {
    revoking.value = ''
  }
}

onMounted(reload)
onBeforeUnmount(() => controller.abort())
</script>

<style scoped>
.project-devices p { margin: 0 0 10px; color: var(--td-text-color-secondary); }
.project-devices__row { display: flex; align-items: center; flex-wrap: wrap; justify-content: space-between; gap: 8px; }
.project-devices__code { margin: 12px 0; padding: 12px; border: 1px solid var(--td-component-stroke); border-radius: 6px; overflow-wrap: anywhere; }
.project-devices ul { list-style: none; margin: 12px 0 0; padding: 0; }
.project-devices li { padding: 8px 0; }
.project-devices__identity { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; overflow-wrap: anywhere; }
.project-devices__identity span { color: var(--td-text-color-secondary); }
</style>
