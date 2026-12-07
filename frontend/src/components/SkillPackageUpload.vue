<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { inspectSkillPackage, uploadSkillPackage, type SkillPackage, type SkillPackageInspection } from '@/api/skill-package'
import { useAuthStore } from '@/stores/auth'
import { MAX_SKILL_BUNDLE_SIZE_BYTES, MAX_SKILL_BUNDLE_SIZE_MB } from '@/utils'

const props = defineProps<{ kbId?: string; replace?: SkillPackage }>()
const emit = defineEmits<{ close: []; saved: [item: SkillPackage] }>()
const { t } = useI18n()
const auth = useAuthStore()
// 预检和提交都绑定到打开对话框时的账号和空间，避免其他标签页切换后误写。
const expectedUserId = auth.user?.id
const expectedTenantId = auth.effectiveTenantId
const file = ref<File | null>(null)
const inspection = ref<SkillPackageInspection | null>(null)
const inspecting = ref(false)
const saving = ref(false)
const error = ref('')
const dragging = ref(false)
const picker = ref<HTMLInputElement | null>(null)
let request: AbortController | undefined

const existing = computed(() => inspection.value?.existing || props.replace)
const title = computed(() => t(props.replace ? 'skillPackages.replace' : props.kbId ? 'skillPackages.uploadLink' : 'skillPackages.upload'))
const submitText = computed(() => t(existing.value ? 'skillPackages.confirmReplace' : props.kbId ? 'skillPackages.uploadLink' : 'skillPackages.upload'))
const close = () => { if (!saving.value) emit('close') }

watch([() => auth.user?.id, () => auth.effectiveTenantId], () => {
  request?.abort()
  emit('close')
}, { flush: 'sync' })
onBeforeUnmount(() => request?.abort())

async function choose(files?: FileList | null) {
  if (!files?.length || saving.value || !expectedUserId || !expectedTenantId || !auth.hasRole('admin')) return
  request?.abort()
  request = undefined
  inspecting.value = false
  inspection.value = null
  file.value = null
  error.value = ''
  const selected = files[0]!
  if (files.length !== 1 || !/\.zip$/i.test(selected.name)) {
    error.value = t('skillPackages.zipOnly')
    return
  }
  if (selected.size > MAX_SKILL_BUNDLE_SIZE_BYTES) {
    error.value = t('settings.sandbox.skillBundleTooLarge', { size: MAX_SKILL_BUNDLE_SIZE_MB })
    return
  }
  const controller = new AbortController()
  request = controller
  file.value = selected
  inspecting.value = true
  try {
    const { data } = await inspectSkillPackage(selected, { expectedUserId, expectedTenantId, signal: controller.signal })
    if (controller.signal.aborted) return
    if (props.replace && data.existing && data.existing.id !== props.replace.id) {
      error.value = t('skillPackages.replaceConflict', { name: data.name })
      return
    }
    inspection.value = data
  } catch (e) {
    if (!controller.signal.aborted) error.value = (e as Error)?.message || t('skillPackages.inspectFailed')
  } finally {
    if (!controller.signal.aborted) inspecting.value = false
  }
}

function onInput(event: Event) {
  const input = event.target as HTMLInputElement
  void choose(input.files)
  input.value = ''
}

function onDrop(event: DragEvent) {
  dragging.value = false
  void choose(event.dataTransfer?.files)
}

async function submit() {
  if (!file.value || !inspection.value || inspecting.value || saving.value || !expectedUserId || !expectedTenantId || !auth.hasRole('admin')) return
  const controller = new AbortController()
  const chosen = file.value
  request = controller
  saving.value = true
  error.value = ''
  try {
    const { data } = await uploadSkillPackage(chosen, {
      replaceId: existing.value?.id, kbId: props.kbId, expectedUserId, expectedTenantId, signal: controller.signal,
    })
    if (!controller.signal.aborted) emit('saved', data)
  } catch (e) {
    if (controller.signal.aborted) return
    if ((e as { $httpStatus?: number }).$httpStatus === 409) {
      inspection.value = null
      error.value = t('skillPackages.conflictChanged')
    } else {
      error.value = (e as Error)?.message || t('skillPackages.uploadFailed')
    }
  } finally {
    if (!controller.signal.aborted) saving.value = false
  }
}
</script>

<template>
  <t-dialog :visible="true" :header="title" :aria-label="title" role="dialog" aria-modal="true" attach="body"
    width="min(520px, calc(100vw - 32px))" :z-index="2700"
    :close-on-overlay-click="false" :close-on-esc-keydown="!saving" :close-btn="!saving"
    :cancel-btn="{ disabled: saving }" :confirm-btn="{ content: submitText, disabled: !inspection || inspecting || saving, loading: saving }"
    @close="close" @confirm="submit">
    <div class="package-upload" data-skill-package-upload>
      <p class="package-upload__hint">{{ $t('skillPackages.uploadHint') }}</p>
      <input ref="picker" hidden type="file" accept=".zip,application/zip" @change="onInput" />
      <button type="button" class="package-upload__drop" :class="{ 'is-dragging': dragging }" :disabled="saving"
        @click="picker?.click()" @dragover.prevent="dragging = !saving" @dragleave="dragging = false" @drop.prevent="onDrop">
        <t-icon name="upload" size="22px" />
        <strong>{{ file?.name || $t('skillPackages.dropZip') }}</strong>
        <span v-if="file">{{ $t('skillPackages.chooseAnother') }}</span>
      </button>
      <p v-if="inspecting" class="package-upload__hint" role="status"><t-loading size="small" /> {{ $t('skillPackages.inspecting') }}</p>
      <t-alert v-if="error" theme="error" :message="error" />
      <template v-if="inspection">
        <dl class="package-upload__meta">
          <div><dt>{{ $t('skillPackages.name') }}</dt><dd>{{ inspection.name }}</dd></div>
          <div><dt>{{ $t('skillPackages.version') }}</dt><dd>{{ inspection.version || $t('skillPackages.unversioned') }}</dd></div>
          <div><dt>{{ $t('skillPackages.fileCount') }}</dt><dd>{{ inspection.file_count }}</dd></div>
          <div v-if="inspection.description"><dt>{{ $t('skillPackages.description') }}</dt><dd>{{ inspection.description }}</dd></div>
        </dl>
        <t-alert v-if="existing" theme="warning" :message="$t('skillPackages.replaceHint', { version: existing.version || $t('skillPackages.unversioned') })" />
      </template>
    </div>
  </t-dialog>
</template>

<style scoped lang="less">
.package-upload { display: grid; gap: 14px; }
.package-upload__hint { margin: 0; color: var(--td-text-color-secondary); }
.package-upload__drop {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 22px 12px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  cursor: pointer;
  overflow-wrap: anywhere;
  span { color: var(--td-text-color-secondary); }
  &:hover, &:focus-visible, &.is-dragging { border-color: var(--td-brand-color); }
}
.package-upload__meta {
  display: grid;
  gap: 8px;
  margin: 0;
  div { display: grid; grid-template-columns: minmax(64px, auto) minmax(0, 1fr); gap: 12px; }
  dt { color: var(--td-text-color-secondary); }
  dd { margin: 0; overflow-wrap: anywhere; }
}
</style>
