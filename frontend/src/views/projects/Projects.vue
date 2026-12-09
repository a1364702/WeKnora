<template>
  <main class="projects-page">
    <header v-if="!selected" class="projects-header">
      <h1>{{ t('projects.title') }}</h1>
      <div class="projects-actions">
        <t-button v-if="requestScope && !auth.isLiteMode" variant="outline" @click="showDevices = true">
          {{ t('projects.devices') }}
        </t-button>
        <t-button v-if="canEdit" theme="primary" @click="showCreate = true">{{ t('projects.create') }}</t-button>
      </div>
    </header>
    <p v-if="loadFailed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadProjects">{{ t('projects.retry') }}</t-link></p>
    <t-loading v-else-if="loading" />
    <p v-else-if="!selected || !requestScope" class="muted">{{ t('projects.empty') }}</p>
    <template v-else>
      <header class="projects-header project-heading">
        <h1><t-icon name="folder" />{{ selected.name }}</h1>
        <div class="projects-actions">
          <RouterLink class="project-new-chat" :to="{ name: 'globalCreatChat', query: { project: selected.id } }">
            <t-icon name="edit" />{{ t('menu.newChat') }}
          </RouterLink>
          <t-button v-if="canEdit" variant="text" shape="square" :title="t('projects.create')"
            :aria-label="t('projects.create')" @click="showCreate = true">
            <template #icon><t-icon name="add" /></template>
          </t-button>
        </div>
      </header>
      <nav class="project-tabs" :aria-label="t('projects.title')">
        <RouterLink v-for="item in tabs" :key="item.id" :aria-current="tab === item.id ? 'page' : undefined"
          :to="{ name: 'projects', query: { project: selected.id, ...(item.id === 'chats' ? {} : { tab: item.id }) } }">
          {{ t(item.label) }}
        </RouterLink>
      </nav>
      <section v-if="tab === 'chats'">
        <p v-if="historyFailed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadHistory">{{ t('projects.retry') }}</t-link></p>
        <t-loading v-else-if="historyLoading" />
        <p v-else-if="!sessions.length" class="muted">{{ t('menu.noSessions') }}</p>
        <ul v-else class="project-history">
          <li v-for="session in sessions" :key="session.id">
            <RouterLink :to="{ name: 'chat', params: { chatid: session.id } }">
              <span class="project-chat-icon"><t-icon :name="session.execution_target === 'local' ? 'laptop' : session.execution_target === 'cloud' ? 'cloud' : 'chat'" /></span>
              <span class="project-chat-title">{{ session.title || t('createChat.newSessionTitle') }}</span>
              <time v-if="session.updated_at" :datetime="session.updated_at">{{ formatArtifactDateTime(session.updated_at) }}</time>
            </RouterLink>
            <t-button v-if="archived && canEdit" size="small" variant="text" @click="restoreSession(session.id)">
              {{ t('projects.workspace.restore') }}
            </t-button>
          </li>
        </ul>
        <t-pagination v-if="total > pageSize" v-model:current="page" :total="total" :page-size="pageSize"
          :show-page-size="false" :show-jumper="false" size="small" />
        <t-button size="small" variant="text" @click="archived = !archived">
          {{ t(archived ? 'projects.workspace.chats' : 'projects.workspace.archived') }}
        </t-button>
      </section>
      <ArtifactLibrary v-else-if="tab === 'artifacts'" :key="`${requestScope.expectedUserId}:${requestScope.expectedTenantId}:${selected.id}`"
        :project-id="selected.id" :project-scope="requestScope" />
      <ProjectSettings v-else :key="`${requestScope.expectedUserId}:${requestScope.expectedTenantId}:${selected.id}`"
        :project="selected" :scope="requestScope" @updated="onUpdated" @devices="showDevices = true" />
    </template>
    <t-dialog :visible="Boolean(action)" :header="action ? t(`projects.workspace.${action}`) : ''"
      :confirm-btn="{ loading: saving, disabled: action === 'rename' && !name.trim() }"
      @close="action = ''" @confirm="applyProjectAction">
      <t-input v-if="action === 'rename'" v-model="name" :maxlength="100" :aria-label="t('projects.name')" @enter="applyProjectAction" />
      <p v-else-if="action">{{ t(`projects.workspace.${action}Confirm`) }}</p>
    </t-dialog>
    <t-dialog v-model:visible="showDevices" :header="t('projects.devices')" :footer="false" destroy-on-close>
      <ProjectDevices v-if="showDevices && requestScope" :scope="requestScope" />
    </t-dialog>
    <t-dialog v-model:visible="showCreate" :header="t('projects.create')" :confirm-btn="confirmButton" @confirm="saveProject()">
      <form class="project-form" @submit.prevent="saveProject()">
        <t-input v-model="name" :aria-label="t('projects.name')" :placeholder="t('projects.name')" :maxlength="100"
          @enter="saveProject()" />
        <t-select v-model="storage" :aria-label="t('projects.storage')" :options="storageOptions" />
        <p class="muted">{{ t('projects.localFilesHint') }}</p>
      </form>
      <t-button v-if="pickDesktopFolder" :disabled="saving" variant="text" @click="saveProject(true)">
        {{ t('projects.fromLocalFolder') }}
      </t-button>
    </t-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getSessionsList, restoreArchivedSession, type SessionSummary } from '@/api/chat'
import { archiveProjectSessions, createProject, listProjects, PROJECTS_CHANGED, removeProject, updateProject, type Project, type ProjectStorage } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'
import ProjectDevices from './ProjectDevices.vue'
import ProjectSettings from './ProjectSettings.vue'
import ArtifactLibrary from '@/views/artifacts/ArtifactLibrary.vue'
import { desktopDeviceBridge } from '@/utils/desktop-cloud'
import { desktopFolderProjectPicker } from '@/utils/desktopFolderProject'
import { formatArtifactDateTime } from '@/utils/sessionArtifacts'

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
const archived = ref(false)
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
const action = ref<'' | 'rename' | 'remove' | 'archive'>('')
const pickDesktopFolder = desktopFolderProjectPicker(window)
const canEdit = computed(() => auth.hasRole('contributor'))
const tabs = [
  { id: 'chats', label: 'projects.workspace.chats' },
  { id: 'artifacts', label: 'projects.workspace.artifacts' },
  { id: 'settings', label: 'projects.workspace.settings' },
]
const tab = computed(() => route.query.tab === 'settings' || route.query.tab === 'artifacts' ? route.query.tab : 'chats')
let projectRequest = 0
let historyRequest = 0
let scope = 0

const selected = computed(() => typeof route.query.project === 'string'
  ? projects.value.find(project => project.id === route.query.project) : projects.value[0])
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
    const response = await getSessionsList(page.value, pageSize, undefined, undefined, projectId, requestScope.value, false, archived.value)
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

async function saveProject(fromDesktop = false) {
  const request = requestScope.value
  const projectName = name.value.trim()
  if ((!fromDesktop && !projectName) || saving.value || !request || !canEdit.value) return
  const currentScope = scope
  saving.value = true
  try {
    const project = fromDesktop ? await pickDesktopFolder?.() : null
    if (currentScope !== scope || (fromDesktop && !project)) return
    const projectId = project?.project_id || (await createProject(projectName, storage.value, request)).data.id
    if (currentScope !== scope) return
    name.value = ''
    showCreate.value = false
    window.dispatchEvent(new Event(PROJECTS_CHANGED))
    await router.replace({ name: 'projects', query: { project: projectId } })
    if (currentScope === scope) await loadProjects()
  } catch {
    if (currentScope === scope) MessagePlugin.error(t('projects.createFailed'))
  } finally {
    if (currentScope === scope) saving.value = false
  }
}

async function restoreSession(sessionId: string) {
  const request = requestScope.value
  if (!request || saving.value || !canEdit.value) return
  const currentScope = scope
  saving.value = true
  try {
    await restoreArchivedSession(sessionId, request)
    if (currentScope !== scope) return
    window.dispatchEvent(new Event(PROJECTS_CHANGED))
    await loadHistory()
  } catch {
    if (currentScope === scope) MessagePlugin.error(t('projects.workspace.saveFailed'))
  } finally {
    if (currentScope === scope) saving.value = false
  }
}

function onUpdated(project: Project) {
  projects.value = projects.value.map(item => item.id === project.id ? project : item)
  window.dispatchEvent(new Event(PROJECTS_CHANGED))
}

async function applyProjectAction() {
  const project = selected.value
  const request = requestScope.value
  const operation = action.value
  if (!project || !request || !operation || !canEdit.value || saving.value || (operation === 'rename' && !name.value.trim())) return

  const currentScope = scope
  saving.value = true
  try {
    if (operation === 'rename') {
      const response = await updateProject(project.id, { name: name.value.trim() }, request)
      if (currentScope === scope) onUpdated(response.data)
    } else if (operation === 'archive') {
      await archiveProjectSessions(project.id, request)
      if (currentScope === scope) await loadHistory()
    } else {
      await removeProject(project.id, request)
      if (currentScope === scope) {
        projects.value = projects.value.filter(item => item.id !== project.id)
        if (route.query.project === project.id) await router.replace({ name: 'projects' })
      }
    }
    if (currentScope === scope) {
      action.value = ''
      if (operation !== 'rename') window.dispatchEvent(new Event(PROJECTS_CHANGED))
    }
  } catch {
    if (currentScope === scope) MessagePlugin.error(t('projects.workspace.saveFailed'))
  } finally {
    if (currentScope === scope) saving.value = false
  }
}

watch([() => selected.value?.id, () => route.query.action], async ([projectId, requested]) => {
  action.value = ''
  if (!projectId || route.query.project !== projectId || !requested) return
  const query = { ...route.query }
  delete query.action
  const currentScope = scope
  await router.replace({ query })
  if (currentScope !== scope || selected.value?.id !== projectId) return

  if (canEdit.value && (requested === 'rename' || requested === 'remove' || requested === 'archive')) {
    name.value = selected.value.name
    action.value = requested
  } else if (requested === 'open-folder') {
    try {
      const bridge = desktopDeviceBridge()
      if (!bridge?.OpenDesktopProjectPrimaryDirectory) throw new Error('Desktop required')
      await bridge.OpenDesktopProjectPrimaryDirectory(projectId)
    } catch {
      MessagePlugin.error(t('projects.workspace.openFailed'))
    }
  }
}, { immediate: true })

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
  archived.value = false
}, { flush: 'sync' })
watch(archived, () => { page.value = 1 }, { flush: 'sync' })
watch([() => selected.value?.id, page, archived], loadHistory, { immediate: true })
onBeforeUnmount(() => { scope++; projectRequest++; historyRequest++ })
</script>

<style scoped>
.projects-page { box-sizing: border-box; width: min(100%, 1120px); height: 100%; margin: 0 auto; overflow: auto; padding: clamp(16px, 4vw, 42px); color: var(--td-text-color-primary); }
.projects-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.projects-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.projects-header h1, .projects-header h2, .projects-header p { margin: 0; overflow-wrap: anywhere; }
.project-heading h1 { display: flex; align-items: center; gap: 14px; font-size: clamp(24px, 3vw, 32px); }
.project-new-chat, .project-tabs a, .project-history a { color: inherit; text-decoration: none; }
.project-new-chat { display: inline-flex; align-items: center; gap: 6px; }
.project-tabs { display: flex; flex-wrap: wrap; gap: 24px; margin: 22px 0 18px; }
.project-tabs a { padding: 6px 0; color: var(--td-text-color-secondary); }
.project-tabs a:hover, .project-tabs a[aria-current] { color: var(--td-text-color-primary); }
.project-history a { display: flex; align-items: center; gap: 14px; padding: 8px 10px; border-radius: 8px; }
.project-history a:hover { background: var(--td-bg-color-container-hover); }
.project-chat-icon { display: grid; place-items: center; width: 26px; height: 26px; flex: none; border-radius: 50%; background: var(--td-brand-color-light); color: var(--td-brand-color); }
.project-chat-title { min-width: 0; flex: 1; overflow-wrap: anywhere; }
.project-history time { font-size: 12px; color: var(--td-text-color-secondary); }
.project-history { padding: 0; list-style: none; }
.muted { color: var(--td-text-color-secondary); }
.project-form { display: grid; gap: 12px; }
.project-form p { margin: 0; }
@media (max-width: 640px) { .project-history a, .project-tabs a { min-height: 44px; box-sizing: border-box; } }
</style>
