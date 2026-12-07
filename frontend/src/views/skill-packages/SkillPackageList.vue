<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import { listKnowledgeBases } from '@/api/knowledge-base'
import { skillPackagePath, type SkillPackage } from '@/api/skill-package'
import SkillPackageDownload from '@/components/SkillPackageDownload.vue'
import SkillPackageFileDialog from '@/components/SkillPackageFileDialog.vue'
import SkillPackageUpload from '@/components/SkillPackageUpload.vue'
import { useSkillPackages } from '@/composables/useSkillPackages'
import { useAuthStore } from '@/stores/auth'

const { t, locale } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const canManage = computed(() => auth.hasRole('admin'))
const query = ref('')
const kbId = ref('')
const kbOptions = ref<Array<{ label: string; value: string }>>([])
const kbLoading = ref(false)
const kbFailed = ref(false)
const showUpload = ref(false)
const showCreate = ref(false)
const scope = computed(() => ({ knowledge_base_id: kbId.value || undefined }))
const { packages, loading, failed, reload } = useSkillPackages(() => scope.value, query)

watch(() => auth.effectiveTenantId, async (tenant, _previous, onCleanup) => {
  let current = true
  onCleanup(() => { current = false })
  showUpload.value = false
  query.value = ''
  kbId.value = ''
  kbOptions.value = []
  kbFailed.value = false
  kbLoading.value = !!tenant
  if (!tenant) return
  try {
    const { data } = await listKnowledgeBases()
    if (current) kbOptions.value = (data || []).map((kb: { id: string; name: string }) => ({ label: kb.name, value: String(kb.id) }))
  } catch {
    if (current) kbFailed.value = true
  } finally {
    if (current) kbLoading.value = false
  }
}, { immediate: true, flush: 'sync' })

function saved() {
  showUpload.value = false
  kbId.value = ''
  query.value = ''
  reload()
  MessagePlugin.success(t('skillPackages.saved'))
}

function created(item: SkillPackage) {
  showCreate.value = false
  MessagePlugin.success(t('skillPackages.saved'))
  void router.push(skillPackagePath(item.id))
}

const formatDate = (value: string) => new Date(value).toLocaleString(locale.value, { dateStyle: 'medium', timeStyle: 'short' })
</script>

<template>
  <main class="package-library">
    <header class="package-library__head">
      <div>
        <h1>{{ $t('skillPackages.title') }}</h1>
        <p>{{ $t('skillPackages.intro') }}</p>
      </div>
      <div v-if="canManage" class="package-library__actions">
        <t-button variant="outline" @click="showUpload = true">
          <template #icon><t-icon name="upload" /></template>
          {{ $t('skillPackages.upload') }}
        </t-button>
        <t-button theme="primary" @click="showCreate = true">
          <template #icon><t-icon name="add" /></template>
          {{ $t('common.create') }}
        </t-button>
      </div>
    </header>

    <div class="package-library__filters">
      <t-input v-model="query" clearable :aria-label="$t('skillPackages.search')" :placeholder="$t('skillPackages.search')">
        <template #prefix-icon><t-icon name="search" /></template>
      </t-input>
      <t-select v-model="kbId" filterable clearable :loading="kbLoading" :disabled="kbFailed" :options="kbOptions"
        :aria-label="$t('skillPackages.kbFilter')" :placeholder="$t('skillPackages.kbFilter')" />
      <span v-if="kbFailed" class="package-library__hint" role="status">{{ $t('skillPackages.kbLoadFailed') }}</span>
    </div>

    <div v-if="loading" class="package-library__state" role="status"><t-loading size="small" /> {{ $t('common.loading') }}</div>
    <div v-else-if="failed" class="package-library__state" role="alert">
      {{ $t('skillPackages.loadFailed') }}
      <t-button size="small" variant="text" @click="reload">{{ $t('skillPackages.retry') }}</t-button>
    </div>
    <t-empty v-else-if="!packages.length" class="package-library__state"
      :description="$t(kbId || query.trim() ? 'skillPackages.noMatches' : 'skillPackages.empty')" />
    <ul v-else class="package-library__list">
      <li v-for="item in packages" :key="item.id" class="package-library__row">
        <t-icon class="package-library__icon" name="folder-zip" size="22px" />
        <div class="package-library__summary">
          <router-link :to="skillPackagePath(item.id)">{{ item.name }}</router-link>
          <p v-if="item.description">{{ item.description }}</p>
        </div>
        <div class="package-library__meta">
          <t-tag size="small" variant="light" :title="$t('skillPackages.version')">{{ item.version || $t('skillPackages.unversioned') }}</t-tag>
          <time v-if="item.updated_at" :datetime="item.updated_at" :title="$t('skillPackages.updatedAt')">{{ formatDate(item.updated_at) }}</time>
        </div>
        <SkillPackageDownload :item="item" compact />
      </li>
    </ul>
    <SkillPackageUpload v-if="showUpload && canManage" @close="showUpload = false" @saved="saved" />
    <SkillPackageFileDialog v-if="showCreate && canManage" mode="create" @close="showCreate = false" @saved="created" />
  </main>
</template>

<style scoped lang="less">
.package-library {
  height: 100%;
  min-width: 0;
  overflow: auto;
  box-sizing: border-box;
  padding: 20px clamp(14px, 3vw, 28px) 28px;
  color: var(--td-text-color-primary);
}
.package-library__head {
  display: flex;
  justify-content: space-between;
  align-items: start;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 18px;
  h1 { margin: 0; font-size: var(--app-text-xl); line-height: 1.4; }
  p { margin: 5px 0 0; color: var(--td-text-color-secondary); }
}
.package-library__actions { display: flex; flex-wrap: wrap; gap: 8px; }
.package-library__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 14px;
  > :first-child { flex: 0 1 260px; }
  > .t-select { width: min(100%, 240px); }
}
.package-library__list { margin: 0; padding: 0; list-style: none; border-top: 1px solid var(--td-component-stroke); }
.package-library__row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 4px;
  border-bottom: 1px solid var(--td-component-stroke);
}
.package-library__icon { flex: none; color: var(--td-brand-color); }
.package-library__summary {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  a { color: var(--td-text-color-primary); font-weight: 600; text-decoration: none; }
  a:hover, a:focus-visible { color: var(--td-brand-color); text-decoration: underline; }
  p { margin: 4px 0 0; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
}
.package-library__meta { display: flex; flex: 0 0 auto; flex-wrap: wrap; align-items: center; justify-content: end; gap: 8px; }
.package-library__meta time, .package-library__hint, .package-library__state { font-size: var(--app-text-sm); color: var(--td-text-color-secondary); }
.package-library__state { padding: 28px 8px; text-align: center; }

@media (max-width: 760px) {
  .package-library__filters > .t-input, .package-library__filters > .t-select { flex: 1 0 100%; width: 100%; }
  .package-library__row { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: start; gap: 6px 8px; }
  .package-library__meta { grid-column: 2 / 4; grid-row: 2; justify-content: start; }
  .package-library__icon { margin-top: 2px; }
}
</style>
