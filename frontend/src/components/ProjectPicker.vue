<template>
  <div class="project-picker">
    <t-icon name="folder" aria-hidden="true" />
    <select :value="modelValue" :aria-label="t('projects.project')" :disabled="loading || saving || failed || disabled"
      @change="onChoice">
      <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
      <optgroup v-if="canCreate" :label="t('projects.create')">
        <option value=":create">{{ t('projects.create') }}</option>
        <option v-if="pickDesktopFolder" value=":desktop-folder">{{ t('projects.fromLocalFolder') }}</option>
      </optgroup>
    </select>
    <button v-if="failed" type="button" class="project-picker__retry" @click="loadProjects">{{ t('projects.retry') }}</button>
    <RouterLink v-if="modelValue" :to="{ name: 'projects', query: { project: modelValue } }">
      {{ t('projects.workspace.home') }}
    </RouterLink>
    <t-dialog v-model:visible="showCreate" :header="t('projects.create')"
      :confirm-btn="{ content: t('projects.create'), disabled: !name.trim(), loading: saving }"
      @confirm="createAndSelect(false)">
      <form class="project-picker__form" @submit.prevent="createAndSelect(false)">
        <t-input v-model="name" :aria-label="t('projects.name')" :placeholder="t('projects.name')" :maxlength="100" />
        <t-select v-model="storage" :aria-label="t('projects.storage')" :options="storageOptions" />
      </form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { createProject, listProjects, moveSessionToProject, PROJECTS_CHANGED, type Project, type ProjectStorage } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'
import { desktopFolderProjectPicker, type DesktopFolderProject } from '@/utils/desktopFolderProject'

const props = defineProps<{
  modelValue: string
  /** 已有会话需先保存项目归属；新会话仅更新待保存的选择。 */
  sessionId?: string
  disabled?: boolean
}>()
const emit = defineEmits<{
  'update:modelValue': [value: string]
  'project-change': [project: Project | undefined]
  /** 原生已建好项目且选择成功后，通知输入区切换到本地模式。 */
  'desktop-project': [project: DesktopFolderProject]
  busy: [value: boolean]
}>()
const { t } = useI18n()
const auth = useAuthStore()
const requestScope = computed(() => auth.user?.id && auth.effectiveTenantId
  ? { expectedUserId: auth.user.id, expectedTenantId: auth.effectiveTenantId } : undefined)
const canCreate = computed(() => Boolean(requestScope.value && auth.hasRole('contributor')))
const pickDesktopFolder = typeof window === 'undefined' ? undefined : desktopFolderProjectPicker(window)
const projects = ref<Project[]>([])
const loading = ref(false)
const saving = ref(false)
const failed = ref(false)
const showCreate = ref(false)
const name = ref('')
const storage = ref<ProjectStorage>('cloud')
let generation = 0

const selectedProject = computed(() => projects.value.find(project => project.id === props.modelValue))
const options = computed(() => [
  { value: '', label: t('projects.noProject') },
  ...projects.value.map(project => ({ value: project.id, label: project.name })),
])
const storageOptions = computed(() => [
  { value: 'cloud', label: t('projects.cloud') },
  { value: 'local', label: t('projects.local') },
])

async function loadProjects() {
  if (!requestScope.value) return
  const request = ++generation
  loading.value = true
  failed.value = false
  try {
    const response = await listProjects(requestScope.value)
    if (request === generation) projects.value = response.data
  } catch {
    if (request === generation) failed.value = true
  } finally {
    if (request === generation) loading.value = false
  }
}

async function moveSelection(value: string) {
  if (!props.sessionId) {
    emit('update:modelValue', value)
    return true
  }
  if (!requestScope.value) return false
  const request = generation
  try {
    const response = await moveSessionToProject(props.sessionId, value || null, requestScope.value)
    if (request !== generation) return false
    emit('update:modelValue', response.data.project_id ?? '')
    window.dispatchEvent(new Event(PROJECTS_CHANGED))
    return true
  } catch {
    if (request === generation) MessagePlugin.error(t('projects.moveFailed'))
    return false
  }
}

async function onChoice(event: Event) {
  const select = event.target as HTMLSelectElement
  const value = select.value
  // 操作项不是项目 ID；等待父组件接受新值之前，继续显示已保存的选择。
  select.value = props.modelValue
  if (saving.value || props.disabled) return

  if (value === ':create') {
    name.value = ''
    storage.value = 'cloud'
    showCreate.value = true
    return
  }
  if (value === ':desktop-folder') {
    await createAndSelect(true)
    return
  }

  const request = generation
  saving.value = true
  emit('busy', true)
  try {
    await moveSelection(value)
  } finally {
    if (request === generation) {
      saving.value = false
      emit('busy', false)
    }
  }
}

async function createAndSelect(fromDesktop: boolean) {
  const scope = requestScope.value
  if (!scope || !canCreate.value || saving.value || props.disabled) return
  if (!fromDesktop && !name.value.trim()) return

  const request = generation
  saving.value = true
  emit('busy', true)
  try {
    // 本地文件夹由原生选择并授权；网页只接收项目元数据，不接触本机路径。
    const desktop = fromDesktop ? await pickDesktopFolder?.() : undefined
    if (request !== generation || (fromDesktop && !desktop)) return

    const project = desktop
      ? { id: desktop.project_id, name: desktop.name, storage_mode: 'local' as const }
      : (await createProject(name.value.trim(), storage.value, scope)).data
    if (request !== generation) return

    projects.value = [...projects.value.filter(item => item.id !== project.id), project]
    window.dispatchEvent(new Event(PROJECTS_CHANGED))
    showCreate.value = false
    if (await moveSelection(project.id) && desktop && request === generation) emit('desktop-project', desktop)
  } catch {
    if (request === generation) MessagePlugin.error(t('projects.createFailed'))
  } finally {
    if (request === generation) {
      saving.value = false
      emit('busy', false)
    }
  }
}

watch(selectedProject, project => emit('project-change', project), { immediate: true })
// 切换会话或账号空间后，旧的列表、创建和移动请求不得回写当前选择。
watch([requestScope, () => props.sessionId], () => {
  generation++
  loading.value = false
  saving.value = false
  emit('busy', false)
  showCreate.value = false
  projects.value = []
  void loadProjects()
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.project-picker { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.project-picker select {
  min-width: 0;
  max-width: min(180px, 100%);
  min-height: 30px;
  padding: 4px 6px;
  border: 1px solid var(--td-component-stroke);
  border-radius: 6px;
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
}
.project-picker a, .project-picker__retry { color: var(--td-brand-color); font-size: 12px; }
.project-picker__retry { background: none; border: 0; padding: 0; cursor: pointer; }
.project-picker__form { display: grid; gap: 12px; }
@media (max-width: 640px) {
  .project-picker select { min-height: 36px; }
}
</style>
