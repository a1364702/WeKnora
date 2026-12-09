<template>
  <section class="project-devices">
    <p>{{ t('projects.devicesHint') }}</p>
    <t-button variant="outline" :loading="loading" @click="reload">{{ t('projects.refreshDevices') }}</t-button>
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
import { listDesktopDevices, revokeDesktopDevice, type DesktopDevice } from '@/api/devices'
import type { ProjectRequestScope } from '@/api/projects'

const props = defineProps<{ scope: ProjectRequestScope }>()
const { t } = useI18n()
const devices = ref<DesktopDevice[]>([])
const loading = ref(false)
const failed = ref(false)
const revoking = ref('')
const controller = new AbortController()
const scope = { ...props.scope, signal: controller.signal }
const activeDevices = computed(() => devices.value.filter(device => !device.revoked_at))
let listRequest = 0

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
.project-devices ul { list-style: none; margin: 12px 0 0; padding: 0; }
.project-devices li { padding: 8px 0; }
.project-devices__identity { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; overflow-wrap: anywhere; }
.project-devices__identity span { color: var(--td-text-color-secondary); }
</style>
