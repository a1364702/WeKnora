<script setup lang="ts">
import { computed, ref } from 'vue'
import { useSkillPackages } from '@/composables/useSkillPackages'
import type { SkillPackage } from '@/api/skill-package'

const props = defineProps<{ title: string; excluded?: string[] }>()
const emit = defineEmits<{ close: []; select: [item: SkillPackage] }>()
const query = ref('')
const scope = {}
const { packages, loading, failed, reload } = useSkillPackages(() => scope, query)
const choices = computed(() => packages.value.filter(item => !props.excluded?.includes(item.id)))
const selected = ref('')
const item = computed(() => choices.value.find(item => item.id === selected.value))
</script>

<template>
  <t-dialog :visible="true" :header="title" :aria-label="title" role="dialog" aria-modal="true" attach="body"
    width="min(480px, calc(100vw - 32px))" :z-index="2700"
    :confirm-btn="{ disabled: !item }" @close="emit('close')" @confirm="item && emit('select', item)">
    <div class="package-picker">
      <t-input v-model="query" clearable :aria-label="$t('skillPackages.search')" :placeholder="$t('skillPackages.search')">
        <template #prefix-icon><t-icon name="search" /></template>
      </t-input>
      <div v-if="loading" class="package-picker__state" role="status"><t-loading size="small" /> {{ $t('common.loading') }}</div>
      <div v-else-if="failed" class="package-picker__state" role="alert">
        {{ $t('skillPackages.loadFailed') }}
        <t-button size="small" variant="text" @click="reload">{{ $t('skillPackages.retry') }}</t-button>
      </div>
      <p v-else-if="!choices.length" class="package-picker__state">{{ $t('skillPackages.noChoices') }}</p>
      <t-radio-group v-else v-model="selected" class="package-picker__choices">
        <t-radio v-for="choice in choices" :key="choice.id" :value="choice.id" class="package-picker__option">
          <strong>{{ choice.name }}</strong>
          <span class="package-picker__version">{{ choice.version || $t('skillPackages.unversioned') }}</span>
          <span v-if="choice.description" class="package-picker__description">{{ choice.description }}</span>
        </t-radio>
      </t-radio-group>
    </div>
  </t-dialog>
</template>

<style scoped lang="less">
.package-picker { display: grid; gap: 12px; }
.package-picker__state { margin: 8px 0; color: var(--td-text-color-secondary); }
.package-picker__choices { display: grid; gap: 4px; max-height: min(320px, 42dvh); overflow: auto; }
.package-picker__option {
  padding: 8px;
  min-width: 0;
  margin: 0;
  border-radius: var(--app-radius-sm);
  overflow-wrap: anywhere;
  &:hover, &:focus-within { background: var(--td-bg-color-container-hover); }
}
.package-picker__version { margin-inline-start: 8px; color: var(--td-text-color-secondary); }
.package-picker__description { display: block; color: var(--td-text-color-secondary); }
</style>
