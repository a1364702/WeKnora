<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { deleteSkillPackage, getSkillPackage, type SkillPackageAuthScope, type SkillPackageDetail } from '@/api/skill-package'
import SkillFilesPanel from '@/components/SkillFilesPanel.vue'
import SkillPackageDownload from '@/components/SkillPackageDownload.vue'
import SkillPackageFileDialog from '@/components/SkillPackageFileDialog.vue'
import SkillPackageReferences from '@/components/SkillPackageReferences.vue'
import SkillPackageUpload from '@/components/SkillPackageUpload.vue'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const auth = useAuthStore()
const canManage = computed(() => auth.hasRole('admin'))
const packageAuth = computed<SkillPackageAuthScope | undefined>(() => {
  const expectedUserId = auth.user?.id
  const expectedTenantId = auth.effectiveTenantId
  if (expectedUserId && expectedTenantId) return { expectedUserId, expectedTenantId }
})
const id = computed(() => String(route.params.id || ''))
const item = ref<SkillPackageDetail | null>(null)
const canEditFiles = computed(() => canManage.value && !!item.value && Number.isInteger(item.value.revision) && item.value.revision >= 0)
const loading = ref(false)
const error = ref<'unavailable' | 'loadFailed' | ''>('')
const showReplace = ref(false)
const showDelete = ref(false)
const deleting = ref(false)
const deleteError = ref('')
const refreshKey = ref(0)
const initialPath = ref('')
const fileAction = ref<{
  mode: 'add' | 'edit' | 'delete'
  target: Pick<SkillPackageDetail, 'id' | 'revision'>
  path?: string
  content?: string
  paths?: string[]
}>()
let deletion: AbortController | undefined

watch([packageAuth, id], () => {
  fileAction.value = undefined
  initialPath.value = ''
}, { flush: 'sync' })

watch([packageAuth, id, refreshKey], async ([scope, packageId], _previous, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  deletion?.abort()
  item.value = null
  error.value = ''
  showReplace.value = showDelete.value = deleting.value = false
  loading.value = !!scope && !!packageId
  if (!scope || !packageId) return
  try {
    const { data } = await getSkillPackage(packageId, { ...scope, signal: controller.signal })
    if (!controller.signal.aborted) {
      item.value = data || null
      if (!data) error.value = 'unavailable'
    }
  } catch (e) {
    if (!controller.signal.aborted) {
      const status = (e as { $httpStatus?: number }).$httpStatus
      error.value = status === 403 || status === 404 ? 'unavailable' : 'loadFailed'
    }
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true, flush: 'sync' })

onBeforeUnmount(() => deletion?.abort())

function back() {
  const previous = window.history.state?.back
  if (typeof previous === 'string' && (
    previous === '/platform/skill-packages' || previous.startsWith('/platform/knowledge-bases/')
  )) router.back()
  else void router.push({ name: 'skillPackageList' })
}

function reload(path = '') {
  initialPath.value = path
  refreshKey.value++
}

function saved() {
  reload()
  MessagePlugin.success(t('skillPackages.saved'))
}

function openFileAction(mode: NonNullable<typeof fileAction.value>['mode'], path?: string, content?: string, paths?: string[]) {
  if (!item.value || !canEditFiles.value) return
  fileAction.value = { mode, target: { id: item.value.id, revision: item.value.revision }, path, content, paths }
}

function fileSaved(_item: SkillPackageDetail, path: string) {
  fileAction.value = undefined
  reload(path)
  MessagePlugin.success(t('skillPackages.saved'))
}

async function remove() {
  const expectedUserId = auth.user?.id
  const expectedTenantId = auth.effectiveTenantId
  if (!item.value || !canManage.value || deleting.value || !expectedUserId || !expectedTenantId) return
  const controller = new AbortController()
  deletion = controller
  deleteError.value = ''
  deleting.value = true
  try {
    await deleteSkillPackage(item.value.id, { expectedUserId, expectedTenantId, signal: controller.signal })
    if (controller.signal.aborted) return
    MessagePlugin.success(t('skillPackages.deleted'))
    await router.replace({ name: 'skillPackageList' })
  } catch (e) {
    if (!controller.signal.aborted) deleteError.value = (e as Error)?.message || t('skillPackages.deleteFailed')
  } finally {
    if (!controller.signal.aborted) deleting.value = false
  }
}
</script>

<template>
  <main class="package-detail">
    <header class="package-detail__head">
      <div class="package-detail__title">
        <t-button theme="default" variant="text" shape="square" :aria-label="$t('skillPackages.back')" @click="back">
          <template #icon><t-icon name="arrow-left" /></template>
        </t-button>
        <h1>{{ item?.name || $t('skillPackages.title') }}</h1>
        <t-tag v-if="item" size="small" variant="light">{{ item.version || $t('skillPackages.unversioned') }}</t-tag>
      </div>
      <div v-if="item" class="package-detail__actions">
        <t-button v-if="canManage" variant="text" @click="showReplace = true">{{ $t('skillPackages.replace') }}</t-button>
        <t-button v-if="canManage" theme="danger" variant="text" @click="deleteError = ''; showDelete = true">{{ $t('common.delete') }}</t-button>
        <SkillPackageDownload :item="item" />
      </div>
    </header>

    <div v-if="loading" class="package-detail__state" role="status"><t-loading size="small" /> {{ $t('common.loading') }}</div>
    <div v-else-if="error" class="package-detail__state" role="alert">
      {{ $t(`skillPackages.${error}`) }}
      <t-button v-if="error === 'loadFailed'" size="small" variant="text" @click="reload(initialPath)">{{ $t('skillPackages.retry') }}</t-button>
    </div>
    <div v-else-if="item" class="package-detail__body">
      <p v-if="item.description" class="package-detail__description">{{ item.description }}</p>
      <div class="package-detail__files">
        <SkillFilesPanel :package-id="item.id" :package-auth="packageAuth" :initial-path="initialPath" :drawer-width="0">
          <template v-if="canEditFiles" #file-actions="{ path, text, paths }">
            <t-button size="small" theme="default" variant="text" @click="openFileAction('add', undefined, undefined, paths)">
              {{ $t('skillPackages.addFile') }}
            </t-button>
            <t-button v-if="text !== undefined" size="small" theme="default" variant="text" @click="openFileAction('edit', path, text)">
              {{ $t('skillPackages.editFile') }}
            </t-button>
            <t-button v-if="path && path !== 'SKILL.md'" size="small" theme="danger" variant="text" @click="openFileAction('delete', path)">
              {{ $t('skillPackages.deleteFile') }}
            </t-button>
          </template>
        </SkillFilesPanel>
      </div>
      <section class="package-detail__references">
        <h2>{{ $t('skillPackages.references') }}</h2>
        <SkillPackageReferences v-if="item.references?.length" :references="item.references" />
        <p v-else>{{ $t('skillPackages.noVisibleReferences') }}</p>
      </section>
    </div>

    <SkillPackageUpload v-if="showReplace && item && canManage" :replace="item" @close="showReplace = false" @saved="saved" />
    <SkillPackageFileDialog v-if="fileAction && canManage" v-bind="fileAction"
      @close="fileAction = undefined" @saved="fileSaved" @conflict="reload" />
    <t-dialog v-if="showDelete && item && canManage" :visible="true" :header="$t('skillPackages.deleteTitle', { name: item.name })"
      :aria-label="$t('skillPackages.deleteTitle', { name: item.name })" role="dialog" aria-modal="true" attach="body"
      width="min(540px, calc(100vw - 32px))" :close-on-overlay-click="false" :close-on-esc-keydown="!deleting" :close-btn="!deleting"
      :confirm-btn="{ content: $t('common.delete'), theme: 'danger', loading: deleting }" :cancel-btn="{ disabled: deleting }"
      @confirm="remove" @close="!deleting && (showDelete = false)">
      <div class="package-detail__delete">
        <p>{{ $t('skillPackages.deleteHint') }}</p>
        <SkillPackageReferences v-if="item.references?.length" :references="item.references" />
        <p v-else>{{ $t('skillPackages.noVisibleReferences') }}</p>
        <t-alert v-if="deleteError" theme="error" :message="deleteError" />
      </div>
    </t-dialog>
  </main>
</template>

<style scoped lang="less">
.package-detail {
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 100%;
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
}
.package-detail__head {
  display: flex;
  flex: 0 0 auto;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 10px clamp(12px, 3vw, 24px);
  border-bottom: 1px solid var(--td-component-stroke);
}
.package-detail__title, .package-detail__actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.package-detail__title h1 { margin: 0; font-size: var(--app-text-xl); overflow-wrap: anywhere; }
.package-detail__body { min-height: 0; overflow: auto; overscroll-behavior: contain; }
.package-detail__files { height: clamp(240px, 58dvh, 800px); border-block: 1px solid var(--td-component-stroke); }
.package-detail__description, .package-detail__references { margin: 0; padding: 12px clamp(14px, 3vw, 28px); overflow-wrap: anywhere; }
.package-detail__references h2 { margin: 4px 0 12px; font-size: var(--app-text-md); }
.package-detail__references p, .package-detail__state, .package-detail__description { color: var(--td-text-color-secondary); }
.package-detail__state { padding: 24px; text-align: center; }
.package-detail__delete { display: grid; gap: 10px; max-height: 55dvh; overflow: auto; }
.package-detail__delete p { margin: 0; }

@media (max-width: 760px) {
  .package-detail { position: fixed; inset: 0; z-index: 1000; }
  .package-detail__head { padding-block-start: max(10px, env(safe-area-inset-top)); }
  .package-detail__files { height: min(66dvh, 720px); }
  .package-detail__references { padding-bottom: max(16px, env(safe-area-inset-bottom)); }
}
</style>
