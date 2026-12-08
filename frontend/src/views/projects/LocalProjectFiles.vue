<template>
  <section class="local-project">
    <div class="local-project__row">
      <h3>{{ t('projects.localRead.title') }}</h3>
      <t-button size="small" variant="outline" :loading="loading" @click="refresh">{{ t('projects.refreshDevices') }}</t-button>
    </div>
    <p v-if="failed" role="alert">{{ t('projects.loadFailed') }}</p>
    <template v-else-if="binding">
      <div class="local-project__row">
        <span>{{ binding.device_name }}：{{ binding.online ? t('projects.online') : t('projects.offline') }}</span>
        <t-popconfirm :content="t('projects.localRead.unbindConfirm')" @confirm="unbind">
          <t-button size="small" theme="danger" variant="text" :loading="unbinding">{{ t('projects.localRead.unbind') }}</t-button>
        </t-popconfirm>
      </div>
      <form v-if="auth.hasRole('contributor')" class="local-project__form" @submit.prevent="confirmPath = path.trim()">
        <t-input v-model="path" :placeholder="t('projects.localRead.path')" :aria-label="t('projects.localRead.path')"
          :maxlength="255" />
        <t-button type="submit" :disabled="!path.trim() || submitting || unbinding">{{ t('projects.localRead.read') }}</t-button>
      </form>
    </template>
    <template v-else-if="!loading && auth.hasRole('contributor')">
      <p>{{ t('projects.localRead.bindHint') }}</p>
      <code>{{ command }}</code>
      <t-button size="small" variant="text" @click="emit('pair')">{{ t('projects.devices') }}</t-button>
    </template>
    <ul v-if="jobs.length">
      <li v-for="job in jobs" :key="job.id">
        <div class="local-project__row">
          <code>{{ job.path }}</code>
          <span>{{ t(statusKeys[job.status] ?? 'projects.localRead.unknown') }}</span>
        </div>
        <details v-if="job.status === 'completed' && job.content !== undefined">
          <summary>{{ t('projects.localRead.result') }}</summary>
          <pre>{{ job.content }}</pre>
        </details>
      </li>
    </ul>
    <t-dialog :visible="Boolean(confirmPath)" :header="t('projects.localRead.read')" :confirm-btn="confirmButton"
      @update:visible="(visible: boolean) => { if (!visible) confirmPath = '' }" @confirm="submitRead">
      <p>{{ t('projects.localRead.confirm', { path: confirmPath }) }}</p>
    </t-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getLocalProjectBinding, listLocalProjectJobs, readLocalProjectFile, removeLocalProjectBinding,
  type LocalProjectBinding, type LocalProjectJob } from '@/api/local-projects'
import type { ProjectRequestScope } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ projectId: string; scope: ProjectRequestScope }>()
const emit = defineEmits<{ pair: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const binding = ref<LocalProjectBinding | null>(null)
const jobs = ref<LocalProjectJob[]>([])
const path = ref('')
const confirmPath = ref('')
const loading = ref(false)
const failed = ref(false)
const submitting = ref(false)
const unbinding = ref(false)
const controller = new AbortController()
const scope = { ...props.scope, signal: controller.signal }
const command = computed(() => `& '.\\WeKnora Lite.exe' --server 'HTTPS_URL' --pair-device --local-project '${props.projectId}'`)
const confirmButton = computed(() => ({ content: t('projects.localRead.read'), loading: submitting.value }))
const statusKeys: Record<string, string> = {
  pending: 'projects.localRead.pending', running: 'projects.localRead.running', completed: 'projects.localRead.completed',
  failed: 'projects.localRead.failed', unknown: 'projects.localRead.unknown', canceled: 'projects.localRead.canceled',
}
let listRequest = 0
let timer: ReturnType<typeof setInterval>

async function refresh() {
  const request = ++listRequest
  loading.value = true
  try {
    const [nextBinding, nextJobs] = await Promise.all([
      getLocalProjectBinding(props.projectId, scope), listLocalProjectJobs(props.projectId, scope),
    ])
    if (!scope.signal.aborted && request === listRequest) {
      binding.value = nextBinding.data
      jobs.value = nextJobs.data
      failed.value = false
    }
  } catch {
    if (!scope.signal.aborted && request === listRequest) failed.value = true
  } finally {
    if (request === listRequest) loading.value = false
  }
}

async function submitRead() {
  if (!confirmPath.value || submitting.value || !binding.value) return
  submitting.value = true
  try {
    await readLocalProjectFile(props.projectId, confirmPath.value, scope)
    if (scope.signal.aborted) return
    path.value = ''
    confirmPath.value = ''
    await refresh()
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.localRead.requestFailed'))
  } finally {
    submitting.value = false
  }
}

async function unbind() {
  if (unbinding.value) return
  unbinding.value = true
  try {
    await removeLocalProjectBinding(props.projectId, scope)
    if (!scope.signal.aborted) {
      binding.value = null
      confirmPath.value = ''
      await refresh()
    }
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.revokeFailed'))
  } finally {
    unbinding.value = false
  }
}

onMounted(() => {
  void refresh()
  timer = setInterval(() => {
    if (!document.hidden && !loading.value && jobs.value.some(job => job.status === 'pending' || job.status === 'running')) void refresh()
  }, 5000)
})
onBeforeUnmount(() => { controller.abort(); clearInterval(timer) })
</script>

<style scoped>
.local-project { border-bottom: 1px solid var(--td-component-stroke); padding-bottom: 12px; }
.local-project__row, .local-project__form { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.local-project__row { justify-content: space-between; }
.local-project__row h3 { margin: 0; }
.local-project__form :deep(.t-input__wrap) { min-width: 150px; flex: 1; }
.local-project ul { margin: 8px 0 0; padding: 0; list-style: none; }
.local-project li { padding: 8px 0; border-top: 1px solid var(--td-component-stroke); }
.local-project code, .local-project pre { white-space: pre-wrap; overflow-wrap: anywhere; }
.local-project pre { max-height: 240px; overflow: auto; }
</style>
