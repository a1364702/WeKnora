<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { setSkillPackageReference, skillPackagePath, type SkillPackage } from '@/api/skill-package'
import SkillPackagePicker from '@/components/SkillPackagePicker.vue'
import SkillPackageReferences from '@/components/SkillPackageReferences.vue'
import SkillPackageUpload from '@/components/SkillPackageUpload.vue'
import { useSkillPackages } from '@/composables/useSkillPackages'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ kbId: string; documentId?: string; canEdit?: boolean }>()
const auth = useAuthStore()
const { t } = useI18n()
const scope = computed(() => props.documentId ? { document_id: props.documentId } : { knowledge_base_id: props.kbId })
const { packages, loading, failed, reload } = useSkillPackages(() => scope.value)
const showPicker = ref(false)
const showUpload = ref(false)
const changing = ref('')
let request: AbortController | undefined

function isLinked(item: SkillPackage) {
  return item.references?.some(reference => props.documentId
    ? reference.document_id === props.documentId && reference.source === 'manual'
    : reference.knowledge_base_id === props.kbId && reference.source === 'direct') ?? false
}

function documentSources(item: SkillPackage) {
  return new Set(item.references?.filter(ref => ref.document_id === props.documentId).map(ref => ref.source))
}

const excluded = computed(() => packages.value.filter(isLinked).map(item => item.id))

watch([() => auth.user?.id, () => auth.effectiveTenantId, () => props.kbId, () => props.documentId], () => {
  request?.abort()
  showPicker.value = showUpload.value = false
  changing.value = ''
}, { flush: 'sync' })
onBeforeUnmount(() => request?.abort())

async function setLink(item: SkillPackage, linked: boolean) {
  const expectedUserId = auth.user?.id
  const expectedTenantId = auth.effectiveTenantId
  if (!props.canEdit || changing.value || !expectedUserId || !expectedTenantId) return
  showPicker.value = false
  changing.value = item.id
  const controller = new AbortController()
  request = controller
  try {
    await setSkillPackageReference(item.id, props.kbId, props.documentId, linked, {
      expectedUserId, expectedTenantId, signal: controller.signal,
    })
    if (!controller.signal.aborted) reload()
  } catch (e) {
    if (!controller.signal.aborted) MessagePlugin.error((e as Error)?.message || t('skillPackages.relationFailed'))
  } finally {
    if (!controller.signal.aborted) changing.value = ''
  }
}
</script>

<template>
  <div class="package-relations" :class="{ 'package-relations--kb': !documentId }">
    <div class="package-relations__heading">
      <h4 v-if="documentId" class="setting-drawer__section-title">{{ $t('skillPackages.related') }}</h4>
      <p v-else class="package-relations__hint">{{ $t('skillPackages.kbHint') }}</p>
      <div v-if="canEdit" class="package-relations__actions">
        <t-button size="small" variant="outline" :disabled="loading || failed || !!changing" @click="showPicker = true">
          <template #icon><t-icon name="link" /></template>
          {{ $t(documentId ? 'skillPackages.linkManual' : 'skillPackages.linkExisting') }}
        </t-button>
        <t-button v-if="!documentId && auth.hasRole('admin')" size="small" theme="primary" @click="showUpload = true">
          <template #icon><t-icon name="upload" /></template>
          {{ $t('skillPackages.uploadLink') }}
        </t-button>
      </div>
    </div>
    <div v-if="loading" class="package-relations__hint" role="status"><t-loading size="small" /> {{ $t('common.loading') }}</div>
    <div v-else-if="failed" class="package-relations__hint" role="alert">
      {{ $t('skillPackages.loadFailed') }}
      <t-button size="small" variant="text" @click="reload">{{ $t('skillPackages.retry') }}</t-button>
    </div>
    <t-empty v-else-if="!packages.length && !documentId" :description="$t('skillPackages.noRelations')" />
    <p v-else-if="!packages.length" class="package-relations__hint">{{ $t('skillPackages.noRelations') }}</p>
    <ul v-else class="package-relations__list">
      <li v-for="item in packages" :key="item.id" class="package-relations__row">
        <div class="package-relations__content">
          <div class="package-relations__line">
            <router-link :to="skillPackagePath(item.id)" class="package-relations__link">{{ item.name }}</router-link>
            <span class="package-relations__version">{{ item.version || $t('skillPackages.unversioned') }}</span>
            <template v-if="documentId">
              <t-tag v-for="source in documentSources(item)" :key="source" size="small" variant="light">{{ $t(`skillPackages.sources.${source}`) }}</t-tag>
            </template>
          </div>
          <p v-if="!documentId && item.description" class="package-relations__hint">{{ item.description }}</p>
          <SkillPackageReferences v-if="!documentId" :references="item.references" :current-kb-id="kbId" />
        </div>
        <t-popconfirm v-if="canEdit && isLinked(item)" theme="warning"
          :popup-props="{ zIndex: 2700 }"
          :content="$t(documentId ? 'skillPackages.unlinkManualHint' : 'skillPackages.unlinkDirectHint')"
          @confirm="setLink(item, false)">
          <t-button size="small" variant="text" :disabled="!!changing" :loading="changing === item.id">
            {{ $t(documentId ? 'skillPackages.unlinkManual' : 'skillPackages.unlinkDirect') }}
          </t-button>
        </t-popconfirm>
      </li>
    </ul>
    <SkillPackagePicker v-if="showPicker && canEdit" :title="$t(documentId ? 'skillPackages.linkManual' : 'skillPackages.linkExisting')"
      :excluded="excluded" @close="showPicker = false" @select="setLink($event, true)" />
    <SkillPackageUpload v-if="showUpload && canEdit && auth.hasRole('admin')" :kb-id="kbId"
      @close="showUpload = false" @saved="showUpload = false; reload()" />
  </div>
</template>

<style scoped lang="less">
.package-relations { display: grid; gap: 10px; min-width: 0; }
.package-relations--kb { align-content: start; min-height: 0; overflow: auto; padding-block-end: 24px; }
.package-relations__heading, .package-relations__actions, .package-relations__line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.package-relations__heading { justify-content: space-between; }
.package-relations__hint, .package-relations__version { margin: 0; font-size: var(--app-text-sm); color: var(--td-text-color-secondary); }
.package-relations__hint { overflow-wrap: anywhere; }
.package-relations__list { margin: 0; padding: 0; list-style: none; border-top: 1px solid var(--td-component-stroke); }
.package-relations__row {
  display: flex;
  align-items: start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 2px;
  border-bottom: 1px solid var(--td-component-stroke);
}
.package-relations__content { display: grid; gap: 6px; min-width: 0; }
.package-relations__link { color: var(--td-brand-color); text-decoration: none; font-weight: 500; overflow-wrap: anywhere; }
.package-relations__link:hover, .package-relations__link:focus-visible { text-decoration: underline; }
</style>
