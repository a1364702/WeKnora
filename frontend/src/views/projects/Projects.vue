<template>
  <main class="projects-page">
    <header class="projects-header">
      <h1>{{ t('projects.title') }}</h1>
      <div class="projects-actions">
        <t-button v-if="requestScope && !auth.isLiteMode" variant="outline" @click="showDevices = true">
          {{ t('projects.devices') }}
        </t-button>
        <t-button theme="primary" @click="showCreate = true">{{ t('projects.create') }}</t-button>
      </div>
    </header>
    <p v-if="loadFailed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadProjects">{{ t('projects.retry') }}</t-link></p>
    <t-loading v-else-if="loading" />
    <p v-else-if="!projects.length" class="muted">{{ t('projects.empty') }}</p>
    <div v-else class="projects-layout">
      <nav :aria-label="t('projects.title')" class="projects-list">
        <RouterLink v-for="project in projects" :key="project.id"
          :to="{ name: 'projects', query: { project: project.id } }"
          :aria-current="selected?.id === project.id ? 'true' : undefined">
          <t-icon name="folder" aria-hidden="true" />
          <span>{{ project.name }}</span>
        </RouterLink>
      </nav>
      <section v-if="selected" class="project-detail">
        <div class="projects-header">
          <div>
            <h2>{{ selected.name }}</h2>
            <p class="muted">{{ t('projects.storage') }}: {{ selected.storage_mode === 'cloud' ? t('projects.cloud') : t('projects.local') }}</p>
          </div>
          <RouterLink :to="{ name: 'globalCreatChat', query: { project: selected.id } }">{{ t('menu.newChat') }}</RouterLink>
        </div>
        <ProjectFiles v-if="selected.storage_mode === 'cloud' && requestScope" :key="selected.id"
          :project-id="selected.id" :scope="requestScope" />
        <LocalProjectFiles v-else-if="requestScope && !auth.isLiteMode" :key="selected.id"
          :project-id="selected.id" :scope="requestScope" @pair="showDevices = true" />
        <p v-else class="muted">{{ t('projects.localFilesHint') }}</p>
        <h3>{{ t('projects.conversations') }}</h3>
        <p v-if="historyFailed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadHistory">{{ t('projects.retry') }}</t-link></p>
        <t-loading v-else-if="historyLoading" />
        <p v-else-if="!sessions.length" class="muted">{{ t('menu.noSessions') }}</p>
        <ul v-else class="project-history">
          <li v-for="session in sessions" :key="session.id">
            <RouterLink :to="{ name: 'chat', params: { chatid: session.id } }">
              {{ session.title || t('createChat.newSessionTitle') }}
            </RouterLink>
          </li>
        </ul>
        <t-pagination v-if="total > pageSize" v-model:current="page" :total="total" :page-size="pageSize"
          :show-page-size="false" :show-jumper="false" size="small" />
      </section>
    </div>
    <t-dialog v-model:visible="showDevices" :header="t('projects.devices')" :footer="false" destroy-on-close>
      <ProjectDevices v-if="showDevices && requestScope" :scope="requestScope" />
    </t-dialog>
    <t-dialog v-model:visible="showCreate" :header="t('projects.create')" :confirm-btn="confirmButton" @confirm="saveProject">
      <form class="project-form" @submit.prevent="saveProject">
        <t-input v-model="name" :aria-label="t('projects.name')" :placeholder="t('projects.name')" :maxlength="100"
          @enter="saveProject" />
        <t-select v-model="storage" :aria-label="t('projects.storage')" :options="storageOptions" />
        <p class="muted">{{ t('projects.localFilesHint') }}</p>
      </form>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getSessionsList, type SessionSummary } from '@/api/chat'
import { createProject, listProjects, type Project, type ProjectStorage } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'
import ProjectFiles from './ProjectFiles.vue'
import ProjectDevices from './ProjectDevices.vue'
import LocalProjectFiles from './LocalProjectFiles.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const requestScope = computed(() => auth.user?.id && auth.effectiveTenantId
  ? { expectedUserId: auth.user.id, expectedTenantId: auth.effectiveTenantId } : undefined)
const projects = ref<Project[]>([])
const sessions = ref<SessionSummary[]>([])
const page = ref(1)
const total = ref(0)
const pageSize = 20
const loading = ref(false)
const loadFailed = ref(false)
const historyLoading = ref(false)
const historyFailed = ref(false)
const showCreate = ref(false)
const showDevices = ref(false)
const saving = ref(false)
const name = ref('')
const storage = ref<ProjectStorage>('cloud')
let projectRequest = 0
let historyRequest = 0
let scope = 0

const selected = computed(() => projects.value.find(project => project.id === route.query.project) ?? projects.value[0])
const storageOptions = computed(() => [
  { value: 'cloud', label: t('projects.cloud') },
  { value: 'local', label: t('projects.local') },
])
const confirmButton = computed(() => ({ content: t('projects.create'), disabled: !name.value.trim(), loading: saving.value }))

async function loadProjects() {
  if (!requestScope.value) return
  const request = ++projectRequest
  loading.value = true
  loadFailed.value = false
  try {
    const response = await listProjects(requestScope.value)
    if (request === projectRequest) projects.value = response.data
  } catch {
    if (request === projectRequest) loadFailed.value = true
  } finally {
    if (request === projectRequest) loading.value = false
  }
}

async function loadHistory() {
  const projectId = selected.value?.id
  const request = ++historyRequest
  historyFailed.value = false
  historyLoading.value = Boolean(projectId)
  sessions.value = []
  if (!projectId || !requestScope.value) return
  try {
    const response = await getSessionsList(page.value, pageSize, undefined, undefined, projectId, requestScope.value)
    if (request === historyRequest) {
      sessions.value = response.data
      total.value = response.total
    }
  } catch {
    if (request === historyRequest) historyFailed.value = true
  } finally {
    if (request === historyRequest) historyLoading.value = false
  }
}

async function saveProject() {
  const projectName = name.value.trim()
  if (!projectName || saving.value || !requestScope.value) return
  const currentScope = scope
  saving.value = true
  try {
    const response = await createProject(projectName, storage.value, requestScope.value)
    if (currentScope !== scope) return
    name.value = ''
    showCreate.value = false
    await router.replace({ name: 'projects', query: { project: response.data.id } })
    if (currentScope === scope) await loadProjects()
  } catch {
    if (currentScope === scope) MessagePlugin.error(t('projects.createFailed'))
  } finally {
    if (currentScope === scope) saving.value = false
  }
}

watch(requestScope, () => {
  scope++
  projectRequest++
  historyRequest++
  loading.value = false
  loadFailed.value = false
  projects.value = []
  showCreate.value = false
  showDevices.value = false
  saving.value = false
  name.value = ''
  void loadProjects()
}, { immediate: true, flush: 'sync' })
watch(() => selected.value?.id, () => {
  total.value = 0
  page.value = 1
}, { flush: 'sync' })
watch([() => selected.value?.id, page], loadHistory, { immediate: true })
onBeforeUnmount(() => { scope++; projectRequest++; historyRequest++ })
</script>

<style scoped>
.projects-page { box-sizing: border-box; height: 100%; overflow: auto; padding: clamp(16px, 4vw, 40px); color: var(--td-text-color-primary); }
.projects-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.projects-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.projects-header h1, .projects-header h2, .projects-header p { margin: 0; overflow-wrap: anywhere; }
.projects-layout { display: grid; grid-template-columns: minmax(150px, 240px) minmax(0, 1fr); gap: 24px; }
.projects-list { min-width: 0; display: grid; align-content: start; gap: 4px; }
.projects-list a, .project-history a { display: flex; align-items: center; gap: 8px; padding: 10px 12px; border-radius: 6px; color: inherit; overflow-wrap: anywhere; text-decoration: none; }
.projects-list .t-icon { flex: none; }
.projects-list a[aria-current], .projects-list a:hover, .project-history a:hover { background: var(--td-bg-color-container-hover); }
.project-history { padding: 0; list-style: none; }
.project-detail { border: 1px solid var(--td-component-stroke); border-radius: 8px; padding: 16px; }
.project-detail .projects-header > a { color: var(--td-brand-color); }
.muted { color: var(--td-text-color-secondary); }
.project-form { display: grid; gap: 12px; }
.project-form p { margin: 0; }
@media (max-width: 640px) { .projects-layout { grid-template-columns: minmax(0, 1fr); gap: 12px; } }
</style>
