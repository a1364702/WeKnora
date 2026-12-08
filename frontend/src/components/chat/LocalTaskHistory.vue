<template>
  <section class="local-task-history" :aria-label="t('projects.execution.localHistory')">
    <div class="local-task-history__row">
      <h3>{{ t('projects.execution.localHistory') }}</h3>
      <t-button size="small" variant="text" :loading="loading" @click="refresh">{{ t('projects.execution.refreshHistory') }}</t-button>
    </div>
    <p v-if="failed" role="alert">{{ t('projects.loadFailed') }}</p>
    <p v-else-if="!loading && !jobs.length" role="status">{{ t('projects.execution.emptyHistory') }}</p>
    <ul>
      <li v-for="job in jobs" :key="job.id">
        <div class="local-task-history__row">
          <span>{{ t(job.operation === 'list' ? 'projects.execution.list' : 'projects.localRead.read') }}: <code>{{ job.path }}</code></span>
          <span role="status">{{ t(statusLabels[job.status] ?? 'projects.localRead.unknown') }}</span>
        </div>
        <pre v-if="job.status === 'completed' && job.content !== undefined">{{ job.content }}</pre>
        <template v-if="job.status === 'completed' && job.operation === 'list'">
          <ul v-if="job.entries?.length" class="local-task-history__entries">
            <li v-for="entry in job.entries" :key="entry.name">{{ entry.name }}{{ entry.kind === 'directory' ? '/' : '' }}</li>
          </ul>
          <p v-else>{{ t('projects.execution.emptyFolder') }}</p>
          <p v-if="job.truncated">{{ t('projects.execution.truncated') }}</p>
        </template>
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
import { onActivated, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listLocalProjectJobs, type LocalProjectJob } from '@/api/local-projects'
import type { ProjectRequestScope } from '@/api/projects'

const props = defineProps<{
  projectId: string
  sessionId: string
  /** 与会话绑定的账号和空间；不能用未限定的项目级历史代替。 */
  scope: ProjectRequestScope
}>()
const { t } = useI18n()
const jobs = ref<LocalProjectJob[]>([])
const failed = ref(false)
const loading = ref(false)
const active = () => jobs.value.some(job => job.status === 'pending' || job.status === 'running')
const statusLabels: Record<string, string> = {
  pending: 'projects.localRead.pending',
  running: 'projects.execution.running',
  completed: 'projects.localRead.completed',
  failed: 'projects.execution.failed',
  unknown: 'projects.localRead.unknown',
  canceled: 'projects.localRead.canceled',
  expired: 'projects.localRead.expired',
}
let controller: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

async function load() {
  controller?.abort()
  clearTimeout(timer)
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true

  try {
    const response = await listLocalProjectJobs(props.projectId, { ...props.scope, signal }, props.sessionId)
    if (signal.aborted) return

    // 即使收到旧版 API 的项目级响应，也不能将未归属本会话的结果放进对话。
    jobs.value = response.data.filter(job => job.session_id === props.sessionId)
    failed.value = false
  } catch {
    if (!signal.aborted) failed.value = true
  } finally {
    if (!signal.aborted) {
      loading.value = false
      // 有未完成任务才轮询；终态和空列表由手动刷新或窗口恢复时更新。
      if (active()) timer = setTimeout(load, 5000)
    }
  }
}

function refresh() {
  if (!loading.value && document.visibilityState !== 'hidden') void load()
}

/** 先显示本会话刚入队的任务，再从服务端校准状态。 */
function add(job: LocalProjectJob) {
  if (job.session_id !== props.sessionId) return
  jobs.value = [job, ...jobs.value.filter(item => item.id !== job.id)]
  void load()
}

watch(() => [props.projectId, props.sessionId, props.scope], () => {
  jobs.value = []
  failed.value = false
  void load()
}, { immediate: true })

onActivated(refresh)
onMounted(() => {
  window.addEventListener('focus', refresh)
  document.addEventListener('visibilitychange', refresh)
})
onBeforeUnmount(() => {
  window.removeEventListener('focus', refresh)
  document.removeEventListener('visibilitychange', refresh)
  controller?.abort()
  clearTimeout(timer)
})
defineExpose({ add })
</script>

<style scoped>
.local-task-history { margin: 16px 0; padding: 12px; border: 1px solid var(--td-component-stroke); border-radius: 8px; }
.local-task-history h3, .local-task-history p { margin: 0; font-size: 13px; }
.local-task-history ul { list-style: none; padding: 0; margin: 0; }
.local-task-history > ul > li { margin-top: 8px; padding-top: 8px; border-top: 1px solid var(--td-component-stroke); }
.local-task-history__row { display: flex; flex-wrap: wrap; gap: 4px 12px; justify-content: space-between; }
.local-task-history pre, .local-task-history__entries { max-height: 240px; overflow: auto; }
.local-task-history pre, .local-task-history code, .local-task-history li { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
