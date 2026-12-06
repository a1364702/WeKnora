<template>
  <div>
    <header class="section-header">
      <h2>{{ t('todos.title') }}</h2>
      <p class="section-description">{{ t('settings.todos.description') }}</p>
    </header>

    <div class="settings-group">
      <section class="setting-row">
        <div class="setting-info">
          <h3 class="setting-label">{{ t('settings.todos.inAppTitle') }}</h3>
          <p class="setting-desc">{{ t('settings.todos.inAppDescription') }}</p>
        </div>
        <t-button variant="outline" theme="default" @click="emit('open-todos')">
          {{ t('settings.todos.openTodos') }}
        </t-button>
      </section>

      <section class="setting-row">
        <div class="setting-info">
          <h3 class="setting-label">{{ t('settings.todos.imTitle') }}</h3>
          <p class="setting-desc">{{ t('settings.todos.receiveIMDescription') }}</p>
          <p v-if="imAvailable" class="setting-desc">
            {{ t('settings.todos.imDescription', { personalAccount: t('imPersonalAccount.title') }) }}
          </p>
          <p v-if="preferenceError" class="setting-error" role="alert">{{ t(preferenceError) }}</p>
        </div>
        <div class="setting-actions">
          <t-button v-if="receiveIMReminders === null && preferenceError" variant="outline" @click="requestPreference()">
            {{ t('common.retry') }}
          </t-button>
          <t-switch v-else :value="receiveIMReminders ?? false" :loading="busy"
            :disabled="busy || receiveIMReminders === null" :aria-label="t('settings.todos.imTitle')"
            @change="savePreference" />
          <t-button v-if="imAvailable" variant="outline" theme="default" @click="emit('open-im')">
            {{ t('settings.todos.manageIM') }}
          </t-button>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { todoPreferencesApi } from '@/api/todos'
import { useAuthStore } from '@/stores/auth'

defineProps<{ imAvailable: boolean }>()
const emit = defineEmits<{
  'open-todos': []
  'open-im': []
}>()
const { t } = useI18n()
const auth = useAuthStore()
const accountId = computed(() => auth.isLoggedIn ? auth.currentUserId : '')
const receiveIMReminders = ref<boolean | null>(null)
const busy = ref(false)
const preferenceError = ref('')
let scope: AbortController

watch(accountId, (id, _previous, onCleanup) => {
  const controller = new AbortController()
  scope = controller
  onCleanup(() => controller.abort())
  receiveIMReminders.value = null
  busy.value = false
  preferenceError.value = ''
  if (id) void requestPreference()
}, { immediate: true, flush: 'sync' })

async function savePreference(value: unknown) {
  if (typeof value !== 'boolean' || receiveIMReminders.value === null || receiveIMReminders.value === value) return
  await requestPreference(value)
}

async function requestPreference(value?: boolean) {
  const id = accountId.value
  if (!id || busy.value) return
  const { signal } = scope
  busy.value = true
  preferenceError.value = ''
  try {
    const preferences = value === undefined
      ? await todoPreferencesApi.get(signal, id)
      : await todoPreferencesApi.update(value, signal, id)
    if (!signal.aborted) receiveIMReminders.value = preferences.receive_im_reminders
  } catch {
    if (!signal.aborted) {
      preferenceError.value = value === undefined ? 'settings.todos.preferenceLoadFailed' : 'common.saveFailed'
    }
  } finally {
    if (!signal.aborted) busy.value = false
  }
}
</script>

<style scoped lang="less">
@import (reference) '@/components/css/settings-section.less';

.section-header {
  .settings-section-header();
}

.setting-row {
  .setting-row();
  flex-wrap: wrap;
  gap: 12px 24px;
}

.setting-info {
  .setting-info();
  flex-basis: 260px;
  max-width: none;

  .setting-label {
    margin-top: 0;
  }
}

.setting-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.setting-error {
  margin: 4px 0 0;
  color: var(--td-error-color);
}
</style>
