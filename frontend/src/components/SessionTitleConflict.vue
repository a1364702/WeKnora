<template>
  <t-dialog
    visible
    attach="body"
    :header="t('menu.renameConflict')"
    :close-on-overlay-click="false"
    :confirm-btn="{ content: t('menu.overwriteTitle'), theme: 'danger', loading: draft.saving }"
    :cancel-btn="{ content: t('menu.keepCurrentTitle'), disabled: draft.saving }"
    @confirm="emit('confirm')"
    @close="emit('close')"
  >
    <div class="session-title-conflict">
      {{ t('menu.renameConflictBody', { current: draft.conflict, draft: draft.title }) }}
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { SessionTitleDraft } from './sessionTitleEdit'

defineProps<{ draft: SessionTitleDraft }>()
const emit = defineEmits<{ confirm: []; close: [] }>()
const { t } = useI18n()
</script>

<style scoped>
.session-title-conflict {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
