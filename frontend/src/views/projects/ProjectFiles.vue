<template>
  <section class="project-files">
    <div class="project-files__header">
      <h3>{{ t('projects.files') }}</h3>
      <t-button size="small" variant="outline" :loading="uploading" @click="input?.click()">
        {{ t('projects.uploadFile') }}
      </t-button>
      <input ref="input" type="file" hidden @change="upload" />
    </div>
    <p class="project-files__hint">{{ t('projects.cloudFilesHint') }}</p>
    <p v-if="failed" role="alert">{{ t('projects.loadFailed') }} <t-link @click="loadFiles">{{ t('projects.retry') }}</t-link></p>
    <t-loading v-else-if="loading" />
    <p v-else-if="!files.length" class="project-files__hint">{{ t('projects.noFiles') }}</p>
    <ul v-else>
      <li v-for="file in files" :key="file.id">
        <span>{{ file.name }}</span>
        <t-button size="small" variant="text" :loading="downloading === file.id"
          :disabled="Boolean(downloading)" @click="download(file)">{{ t('projects.downloadFile') }}</t-button>
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { downloadProjectFile, listProjectFiles, uploadProjectFile, type ProjectFile, type ProjectRequestScope } from '@/api/projects'

const props = defineProps<{ projectId: string; scope: ProjectRequestScope }>()
const { t } = useI18n()
const input = ref<HTMLInputElement>()
const files = ref<ProjectFile[]>([])
const loading = ref(false)
const failed = ref(false)
const uploading = ref(false)
const downloading = ref('')
const controller = new AbortController()
const scope = { ...props.scope, signal: controller.signal }
let request = 0

async function loadFiles() {
  const current = ++request
  loading.value = true
  failed.value = false
  try {
    const response = await listProjectFiles(props.projectId, scope)
    if (!scope.signal.aborted && current === request) files.value = response.data
  } catch {
    if (!scope.signal.aborted && current === request) failed.value = true
  } finally {
    if (!scope.signal.aborted && current === request) loading.value = false
  }
}

async function upload(event: Event) {
  const element = event.target as HTMLInputElement
  const file = element.files?.[0]
  element.value = ''
  if (!file || uploading.value) return
  uploading.value = true
  try {
    await uploadProjectFile(props.projectId, file, scope)
    if (!scope.signal.aborted) await loadFiles()
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.uploadFailed'))
  } finally {
    uploading.value = false
  }
}

async function download(file: ProjectFile) {
  if (downloading.value) return
  downloading.value = file.id
  try {
    await downloadProjectFile(props.projectId, file, scope)
  } catch {
    if (!scope.signal.aborted) MessagePlugin.error(t('projects.downloadFailed'))
  } finally {
    downloading.value = ''
  }
}

onMounted(loadFiles)
onBeforeUnmount(() => controller.abort())
</script>

<style scoped>
.project-files { border-bottom: 1px solid var(--td-component-stroke); padding-bottom: 12px; }
.project-files__header, .project-files li { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.project-files__header h3, .project-files__hint { margin: 0; }
.project-files__hint { color: var(--td-text-color-secondary); }
.project-files ul { margin: 8px 0 0; padding: 0; list-style: none; }
.project-files li span { min-width: 0; overflow-wrap: anywhere; }
</style>
