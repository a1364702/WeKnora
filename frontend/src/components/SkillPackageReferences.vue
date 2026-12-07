<script setup lang="ts">
import { computed } from 'vue'
import type { SkillPackageReference } from '@/api/skill-package'

const props = defineProps<{ references?: SkillPackageReference[]; currentKbId?: string }>()
const groups = computed(() => {
  const byKnowledgeBase = new Map<string, {
    id: string
    name: string
    direct: boolean
    documents: Map<string, { id: string; name: string; sources: Set<SkillPackageReference['source']> }>
  }>()
  for (const reference of props.references || []) {
    const id = reference.knowledge_base_id
    if (!id || (props.currentKbId && props.currentKbId !== id)) continue
    let kb = byKnowledgeBase.get(id)
    if (!kb) {
      kb = { id, name: reference.knowledge_base_name, direct: false, documents: new Map() }
      byKnowledgeBase.set(id, kb)
    }
    if (reference.source === 'direct') kb.direct = true
    if (!reference.document_id || !reference.document_name) continue
    let doc = kb.documents.get(reference.document_id)
    if (!doc) {
      doc = { id: reference.document_id, name: reference.document_name, sources: new Set() }
      kb.documents.set(doc.id, doc)
    }
    doc.sources.add(reference.source)
  }
  return [...byKnowledgeBase.values()]
})
</script>

<template>
  <ul v-if="groups.length" class="package-refs">
    <li v-for="kb in groups" :key="kb.id">
      <div v-if="!currentKbId || kb.direct" class="package-refs__line">
        <router-link v-if="!currentKbId" class="package-refs__link"
          :to="{ name: 'knowledgeBaseDetail', params: { kbId: kb.id }, query: { tab: 'skill-packages' } }">
          <t-icon name="folder" /> {{ kb.name || $t('menu.knowledgeBase') }}
        </router-link>
        <t-tag v-if="kb.direct" size="small" variant="light">{{ $t('skillPackages.sources.direct') }}</t-tag>
      </div>
      <ul v-if="kb.documents.size" class="package-refs__documents" :class="{ 'package-refs__documents--nested': !currentKbId }">
        <li v-for="doc in kb.documents.values()" :key="doc.id" class="package-refs__line">
          <router-link class="package-refs__link"
            :to="{ name: 'knowledgeBaseDetail', params: { kbId: kb.id }, query: { knowledge_id: doc.id } }">
            <t-icon name="file" /> {{ doc.name }}
          </router-link>
          <t-tag v-for="source in doc.sources" :key="source" size="small" variant="light">{{ $t(`skillPackages.sources.${source}`) }}</t-tag>
        </li>
      </ul>
    </li>
  </ul>
</template>

<style scoped lang="less">
.package-refs, .package-refs__documents { display: grid; gap: 6px; list-style: none; padding: 0; margin: 0; }
.package-refs__documents--nested { padding-inline-start: 16px; margin-top: 6px; }
.package-refs__line { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; min-width: 0; }
.package-refs__link {
  display: inline-flex;
  align-items: baseline;
  gap: 5px;
  max-width: 100%;
  font-size: var(--app-text-sm);
  color: var(--td-brand-color);
  overflow-wrap: anywhere;
  text-decoration: none;
  &:hover, &:focus-visible { text-decoration: underline; }
  .t-icon { flex: none; }
}
</style>
