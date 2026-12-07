<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createSkillPackage, patchSkillPackageFiles, type SkillPackageDetail } from '@/api/skill-package'
import { useAuthStore } from '@/stores/auth'
import { copyWithToast } from '@/utils/clipboard'

const props = defineProps<{
  mode: 'create' | 'add' | 'edit' | 'delete'
  target?: Pick<SkillPackageDetail, 'id' | 'revision'>
  path?: string
  content?: string
  paths?: string[]
}>()
const emit = defineEmits<{
  close: []
  saved: [item: SkillPackageDetail, path: string]
  conflict: [path: string]
}>()
const { t } = useI18n()
const auth = useAuthStore()
const expectedUserId = auth.user?.id
const expectedTenantId = auth.effectiveTenantId
const pathDraft = ref('')
const text = ref(props.mode === 'create'
  ? `---\nname: my-skill\ndescription: ${JSON.stringify(t('skillPackages.bootstrapDescription'))}\n---\n\n${t('skillPackages.bootstrapBody')}\n`
  : props.content ?? '')
const saving = ref(false)
const conflicted = ref(false)
const error = ref('')
let request: AbortController | undefined

const title = computed(() => {
  switch (props.mode) {
    case 'create': return t('skillPackages.createTitle')
    case 'add': return t('skillPackages.addFile')
    case 'edit': return t('skillPackages.editFile')
    case 'delete': return t('skillPackages.deleteFile')
  }
})
const path = computed(() => props.mode === 'create' ? 'SKILL.md'
  : props.mode === 'add' ? pathDraft.value.trim() : props.path || '')
const pathError = computed(() => {
  if (props.mode !== 'add' || !path.value) return ''
  // Require a canonical path so the add action cannot overwrite an existing file via an alias.
  const parts = path.value.split('/')
  if (/[\\\x00-\x1f\x7f]/.test(path.value) || parts[0]?.includes(':') || parts.some((part) => !part || part === '.' || part === '..')) {
    return t('skillPackages.invalidFilePath')
  }
  if (props.paths?.some((existing) => existing === path.value
    || existing.startsWith(`${path.value}/`) || path.value.startsWith(`${existing}/`))) {
    return t('skillPackages.filePathTaken')
  }
  return ''
})
const canSubmit = computed(() => {
  if (saving.value || conflicted.value || !path.value || pathError.value) return false
  if (props.mode === 'create') return !!text.value.trim()
  if (!props.target || !Number.isInteger(props.target.revision) || props.target.revision < 0) return false
  if (props.mode === 'delete') return path.value !== 'SKILL.md'
  return props.mode === 'add' || (props.content !== undefined && text.value !== props.content)
})

watch([() => auth.user?.id, () => auth.effectiveTenantId], () => {
  request?.abort()
  emit('close')
}, { flush: 'sync' })
onBeforeUnmount(() => request?.abort())

function close() {
  if (!saving.value) emit('close')
}

async function submit() {
  if (!canSubmit.value || !expectedUserId || !expectedTenantId || !auth.hasRole('admin')) return
  const controller = new AbortController()
  request = controller
  const scope = { expectedUserId, expectedTenantId, signal: controller.signal }
  const filePath = path.value
  const target = props.target
  saving.value = true
  error.value = ''
  try {
    const files = { [filePath]: text.value }
    if (props.mode === 'create') {
      const { data } = await createSkillPackage(files, scope)
      if (!scope.signal.aborted) emit('saved', data, filePath)
    } else if (target) {
      const changes = props.mode === 'delete' ? { delete_files: [filePath] } : { files }
      const { data } = await patchSkillPackageFiles(target.id, { revision: target.revision, ...changes }, scope)
      if (!scope.signal.aborted) emit('saved', data, filePath)
    }
  } catch (e) {
    if (scope.signal.aborted) return
    if ((e as { $httpStatus?: number }).$httpStatus === 409) {
      if (props.mode === 'create') {
        error.value = t('skillPackages.nameTaken')
      } else {
        conflicted.value = true
        emit('conflict', filePath)
      }
    } else {
      error.value = (e as Error).message || t('skillPackages.fileSaveFailed')
    }
  } finally {
    if (!scope.signal.aborted) saving.value = false
  }
}
</script>

<template>
  <t-dialog :visible="true" :header="title" :aria-label="title" role="dialog" aria-modal="true" attach="body"
    :width="mode === 'delete' ? 'min(480px, calc(100vw - 32px))' : 'min(680px, calc(100vw - 32px))'" :z-index="2700"
    :close-on-overlay-click="false" :close-on-esc-keydown="!saving" :close-btn="!saving"
    :cancel-btn="{ content: $t(conflicted ? 'common.close' : 'common.cancel'), disabled: saving }"
    :confirm-btn="conflicted ? null : {
      content: $t(mode === 'delete' ? 'common.delete' : mode === 'create' ? 'common.create' : 'common.save'),
      theme: mode === 'delete' ? 'danger' : 'primary',
      disabled: !canSubmit,
      loading: saving,
    }" @close="close" @confirm="submit">
    <div class="package-file-dialog">
      <t-alert v-if="conflicted" theme="warning" :message="$t('skillPackages.fileConflict')" />
      <t-alert v-else-if="error" theme="error" :message="error" />
      <label v-if="mode === 'add'" class="package-file-dialog__field">
        <span>{{ $t('skillPackages.filePath') }}</span>
        <t-input v-model="pathDraft" placeholder="references/guide.md" :spell-check="false" autocomplete="off" autofocus
          :readonly="saving || conflicted" :status="pathError ? 'error' : 'default'" :tips="pathError" />
      </label>
      <p v-else-if="mode === 'delete'">{{ $t('skillPackages.deleteFilePrompt', { path }) }}</p>
      <label v-if="mode !== 'delete'" class="package-file-dialog__field">
        <span>{{ mode === 'add' ? $t('skillPackages.fileText') : path }}</span>
        <t-textarea v-model="text" class="package-file-dialog__editor" :autosize="{ minRows: 8, maxRows: 16 }"
          :autofocus="mode !== 'add'" :readonly="saving || conflicted" />
      </label>
      <t-button v-if="conflicted && mode !== 'delete' && text" class="package-file-dialog__copy" variant="outline"
        @click="copyWithToast(text, 'common.copied')">{{ $t('skillPackages.copyDraft') }}</t-button>
    </div>
  </t-dialog>
</template>

<style scoped lang="less">
.package-file-dialog {
  display: grid;
  gap: 12px;
  min-width: 0;
  overflow-wrap: anywhere;
  p { margin: 0; }
}
.package-file-dialog__field {
  display: grid;
  min-width: 0;
  gap: 6px;
  color: var(--td-text-color-secondary);
}
.package-file-dialog__editor :deep(textarea) {
  font-family: var(--td-font-family-mono);
  max-height: 45dvh;
}
.package-file-dialog__copy { justify-self: start; }
</style>
