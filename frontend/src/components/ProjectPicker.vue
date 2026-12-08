<template>
  <div class="project-picker">
    <t-icon name="folder" aria-hidden="true" />
    <select v-model="selection" :aria-label="t('projects.project')" :disabled="loading || saving || failed"
      @change="selectProject(selection)">
      <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
    </select>
    <button v-if="failed" type="button" class="project-picker__retry" @click="loadProjects">{{ t('projects.retry') }}</button>
    <RouterLink :to="{ name: 'projects', query: selection ? { project: selection } : {} }">
      {{ t('projects.manage') }}
    </RouterLink>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listProjects, moveSessionToProject, type Project } from '@/api/projects'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ modelValue: string; sessionId?: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const auth = useAuthStore()
const requestScope = computed(() => auth.user?.id && auth.effectiveTenantId
  ? { expectedUserId: auth.user.id, expectedTenantId: auth.effectiveTenantId } : undefined)
const projects = ref<Project[]>([])
const selection = ref(props.modelValue)
const loading = ref(false)
const saving = ref(false)
const failed = ref(false)
let generation = 0

const options = computed(() => [
  { value: '', label: t('projects.noProject') },
  ...projects.value.map(project => ({ value: project.id, label: project.name })),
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

async function selectProject(value: unknown) {
  if (typeof value !== 'string') return
  if (!props.sessionId) {
    emit('update:modelValue', value)
    return
  }
  if (!requestScope.value) return
  const request = generation
  saving.value = true
  try {
    const response = await moveSessionToProject(props.sessionId, value || null, requestScope.value)
    if (request === generation) emit('update:modelValue', response.data.project_id ?? '')
  } catch {
    if (request === generation) {
      selection.value = props.modelValue
      MessagePlugin.error(t('projects.moveFailed'))
    }
  } finally {
    if (request === generation) saving.value = false
  }
}

watch(() => props.modelValue, value => { selection.value = value })
watch(requestScope, () => {
  generation++
  loading.value = false
  saving.value = false
  projects.value = []
  void loadProjects()
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.project-picker { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.project-picker select {
  max-width: min(180px, 100%);
  padding: 4px 6px;
  border: 1px solid var(--td-component-stroke);
  border-radius: 6px;
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
}
.project-picker a, .project-picker__retry { color: var(--td-brand-color); font-size: 12px; }
.project-picker__retry { background: none; border: 0; padding: 0; cursor: pointer; }
</style>
