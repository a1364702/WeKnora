<template>
  <div class="project-settings">
    <section v-if="!auth.isLiteMode" class="settings-block">
      <header>
        <h2>{{ t('projects.workspace.directories') }}</h2>
        <t-button v-if="pickDirectory && canEdit" shape="square" variant="text" :loading="busy"
          :aria-label="t('projects.workspace.addDirectory')" @click="addDirectory">
          <template #icon><t-icon name="add" /></template>
        </t-button>
      </header>
      <t-loading v-if="loading" size="small" />
      <p v-else-if="failed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadDirectories">{{ t('projects.retry') }}</t-link></p>
      <p v-else-if="!directories.length" class="muted">{{ t('projects.workspace.noDirectories') }}</p>
      <ul v-else class="directory-list">
        <li v-for="directory in directories" :key="directory.id">
          <t-icon name="folder" />
          <span>{{ directory.name }}</span>
          <span class="directory-device" :class="{ online: directory.online }">{{ directory.device_name }}</span>
          <t-tag v-if="directory.is_primary" variant="light">{{ t('projects.workspace.primary') }}</t-tag>
          <t-button v-else-if="canEdit" size="small" variant="outline" :disabled="busy" @click="changeDirectory(directory.id, true)">
            {{ t('projects.workspace.setPrimary') }}
          </t-button>
          <t-button v-if="canEdit" size="small" shape="square" variant="text" :disabled="busy"
            :aria-label="t('projects.workspace.removeDirectory', { name: directory.name })"
            @click="changeDirectory(directory.id, false)">
            <template #icon><t-icon name="close" /></template>
          </t-button>
        </li>
      </ul>
      <t-link size="small" @click="emit('devices')">{{ t('projects.devices') }}</t-link>
    </section>

    <section class="settings-block">
      <header>
        <h2>{{ t('projects.workspace.tools') }}</h2>
        <t-button v-if="canEdit" variant="outline" @click="openTools">{{ t('projects.workspace.editTools') }}</t-button>
      </header>
      <p class="muted">{{ t('projects.workspace.toolsHint') }}</p>
      <p class="tool-counts">
        {{ t('projects.workspace.skills') }}: {{ summarize(project.tool_preferences?.skill_names) }}
        <span>{{ t('projects.workspace.mcp') }}: {{ summarize(project.tool_preferences?.mcp_service_ids) }}</span>
      </p>
    </section>

    <ProjectFiles v-if="project.storage_mode === 'cloud'" :project-id="project.id" :scope="scope" />

    <t-dialog v-model:visible="showTools" :header="t('projects.workspace.tools')" width="min(620px, 94vw)"
      :confirm-btn="{ loading: savingTools, disabled: loadingTools || toolsFailed }" @confirm="saveTools">
      <t-loading v-if="loadingTools" />
      <p v-else-if="toolsFailed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadTools">{{ t('projects.retry') }}</t-link></p>
      <div v-else class="tools-form">
        <label for="project-skills">{{ t('projects.workspace.skills') }}</label>
        <t-checkbox v-model="inheritSkills">{{ t('projects.workspace.inherit') }}</t-checkbox>
        <t-select v-if="!inheritSkills" id="project-skills" v-model="skillNames" :options="skillOptions" multiple filterable />
        <label for="project-mcp">{{ t('projects.workspace.mcp') }}</label>
        <t-checkbox v-model="inheritMcp">{{ t('projects.workspace.inherit') }}</t-checkbox>
        <t-select v-if="!inheritMcp" id="project-mcp" v-model="mcpIds" :options="mcpOptions" multiple filterable />
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listMCPServices } from '@/api/mcp-service'
import { listSkillCatalog } from '@/api/skill'
import {
  listProjectDirectories, removeProjectDirectory, setPrimaryProjectDirectory, updateProject,
  type Project, type ProjectDirectory, type ProjectRequestScope,
} from '@/api/projects'
import { useAuthStore } from '@/stores/auth'
import { desktopDeviceBridge } from '@/utils/desktop-cloud'
import ProjectFiles from './ProjectFiles.vue'

const props = defineProps<{ project: Project; scope: ProjectRequestScope }>()
const emit = defineEmits<{ updated: [project: Project]; devices: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const canEdit = computed(() => auth.hasRole('contributor'))
const controller = new AbortController()
const request = { ...props.scope, signal: controller.signal }
const bridge = desktopDeviceBridge()
const pickDirectory = bridge?.AddDesktopProjectDirectory?.bind(bridge)
const directories = ref<ProjectDirectory[]>([])
const loading = ref(false)
const failed = ref(false)
const busy = ref(false)

async function loadDirectories() {
  if (auth.isLiteMode || loading.value || controller.signal.aborted) return
  loading.value = true
  failed.value = false
  try {
    const response = await listProjectDirectories(props.project.id, request)
    if (!controller.signal.aborted) directories.value = response.data
  } catch {
    if (!controller.signal.aborted) failed.value = true
  } finally {
    loading.value = false
  }
}

async function addDirectory() {
  if (!canEdit.value || !pickDirectory || busy.value) return
  busy.value = true
  try {
    if (await pickDirectory(props.project.id)) await loadDirectories()
  } catch {
    if (!controller.signal.aborted) MessagePlugin.error(t('projects.workspace.saveFailed'))
  } finally {
    busy.value = false
  }
}

async function changeDirectory(directoryId: string, primary: boolean) {
  if (!canEdit.value || busy.value) return
  busy.value = true
  try {
    const change = primary ? setPrimaryProjectDirectory : removeProjectDirectory
    await change(props.project.id, directoryId, request)
    await loadDirectories()
  } catch {
    if (!controller.signal.aborted) MessagePlugin.error(t('projects.workspace.saveFailed'))
  } finally {
    busy.value = false
  }
}

const showTools = ref(false)
const loadingTools = ref(false)
const toolsFailed = ref(false)
const savingTools = ref(false)
const inheritSkills = ref(true)
const inheritMcp = ref(true)
const skillNames = ref<string[]>([])
const mcpIds = ref<string[]>([])
const skillOptions = ref<{ label: string; value: string }[]>([])
const mcpOptions = ref<{ label: string; value: string }[]>([])

function summarize(values?: string[] | null) {
  return values == null ? t('projects.workspace.inherit') : values.length
}

function openTools() {
  const preferences = props.project.tool_preferences
  inheritSkills.value = preferences?.skill_names == null
  inheritMcp.value = preferences?.mcp_service_ids == null
  skillNames.value = [...(preferences?.skill_names ?? [])]
  mcpIds.value = [...(preferences?.mcp_service_ids ?? [])]
  showTools.value = true
  void loadTools()
}

async function loadTools() {
  if (loadingTools.value) return
  loadingTools.value = true
  toolsFailed.value = false
  try {
    const [skills, services] = await Promise.all([listSkillCatalog(), listMCPServices()])
    if (controller.signal.aborted) return
    const names = new Set([...skillNames.value, ...(skills.data ?? []).map(skill => skill.name)])
    skillOptions.value = [...names].map(name => ({ label: name, value: name }))
    const labels = new Map(mcpIds.value.map(id => [id, id]))
    for (const service of services) if (service.enabled) labels.set(service.id, service.name)
    mcpOptions.value = [...labels].map(([value, label]) => ({ value, label }))
  } catch {
    if (!controller.signal.aborted) toolsFailed.value = true
  } finally {
    loadingTools.value = false
  }
}

async function saveTools() {
  if (!canEdit.value || loadingTools.value || savingTools.value || toolsFailed.value) return
  savingTools.value = true
  try {
    const response = await updateProject(props.project.id, {
      tool_preferences: {
        skill_names: inheritSkills.value ? null : skillNames.value,
        mcp_service_ids: inheritMcp.value ? null : mcpIds.value,
      },
    }, request)
    if (controller.signal.aborted) return
    emit('updated', response.data)
    showTools.value = false
  } catch {
    if (!controller.signal.aborted) MessagePlugin.error(t('projects.workspace.saveFailed'))
  } finally {
    savingTools.value = false
  }
}

onBeforeUnmount(() => controller.abort())
void loadDirectories()
</script>

<style scoped>
.project-settings, .tools-form { display: grid; gap: 16px; }
.settings-block { min-width: 0; padding: 14px 16px; border: 1px solid var(--td-component-stroke); border-radius: 12px; }
.settings-block header, .directory-list li { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.settings-block header { justify-content: space-between; }
.settings-block h2 { margin: 0; font-size: 15px; font-weight: 600; }
.muted, .directory-device { color: var(--td-text-color-secondary); font-size: 13px; }
.directory-list { display: grid; gap: 4px; padding: 0; list-style: none; }
.directory-list li { min-height: 44px; padding: 0 8px; border-radius: 8px; overflow-wrap: anywhere; }
.directory-list li:hover { background: var(--td-bg-color-container-hover); }
.directory-device { flex: 1; min-width: 90px; }
.directory-device::before { content: ''; display: inline-block; width: 6px; height: 6px; margin: 0 6px 2px 0; border-radius: 50%; background: var(--td-text-color-placeholder); }
.directory-device.online::before { background: var(--td-brand-color); }
.tool-counts { display: flex; gap: 16px; flex-wrap: wrap; }
</style>
