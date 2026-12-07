<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { downloadSkillPackage, type SkillPackage } from '@/api/skill-package'
import { useAuthStore } from '@/stores/auth'

const props = defineProps<{ item: SkillPackage; compact?: boolean }>()
const auth = useAuthStore()
const { t } = useI18n()
const loading = ref(false)
let request: AbortController | undefined
watch(() => auth.effectiveTenantId, () => request?.abort(), { flush: 'sync' })
onBeforeUnmount(() => request?.abort())

async function download() {
  if (loading.value) return
  const controller = new AbortController()
  request = controller
  loading.value = true
  try {
    await downloadSkillPackage(props.item, controller.signal)
  } catch (e) {
    if (!controller.signal.aborted) MessagePlugin.error((e as Error)?.message || t('skillPackages.downloadFailed'))
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
</script>

<template>
  <t-button theme="primary" :size="compact ? 'small' : 'medium'" :variant="compact ? 'outline' : 'base'"
    :loading="loading" @click="download">
    <template #icon><t-icon name="download" /></template>
    {{ $t('skillPackages.download') }}
  </t-button>
</template>
