<template>
  <div class="im-personal-account">
    <t-button variant="outline" @click="open">{{ t('imPersonalAccount.title') }}</t-button>
    <t-dialog :visible="visible" :header="t('imPersonalAccount.title')" :aria-label="t('imPersonalAccount.title')" role="dialog"
      aria-modal="true" :footer="false" width="min(480px, calc(100vw - 24px))" attach="body" @close="close">
      <div v-if="visible" class="im-personal-account-panel">
        <p v-if="linked === true" role="status">{{ t('imPersonalAccount.linked') }}</p>
        <p v-else-if="linked === false" role="status">{{ t('imPersonalAccount.notLinked') }}</p>
        <p v-else-if="pendingAction === 'status'" role="status">{{ t('common.loading') }}</p>
        <p v-if="!enabled">{{ t('imPersonalAccount.channelDisabled') }}</p>
        <p v-if="!websocket">{{ t('imPersonalAccount.requiresWebSocket') }}</p>
        <p v-if="canIssue && linked === false">{{ t('imPersonalAccount.instructions') }}</p>
        <div v-if="canIssue && pairing" class="im-personal-account-command">
          <code>/im-bind {{ pairing.code }}</code>
        </div>
        <p v-if="expired" role="status">{{ t('imPersonalAccount.expired') }}</p>
        <p v-if="failed" role="alert">{{ t('imPersonalAccount.failed') }}</p>
        <p v-if="confirmUnlink">{{ t('imPersonalAccount.unlinkPrompt') }}</p>
        <div class="im-personal-account-actions">
          <template v-if="confirmUnlink">
            <t-button variant="outline" :disabled="!!pendingAction" @click="confirmUnlink = false">{{ t('common.cancel') }}</t-button>
            <t-button theme="danger" :loading="pendingAction === 'unlink'" @click="run('unlink')">{{ t('imPersonalAccount.unlink') }}</t-button>
          </template>
          <template v-else>
            <t-button v-if="canIssue && linked === false && !pairing" theme="primary"
              :loading="pendingAction === 'issue'" :disabled="pendingAction === 'status'" @click="run('issue')">
              {{ t('imPersonalAccount.issue') }}
            </t-button>
            <t-button v-if="linked" variant="outline" :disabled="!!pendingAction" @click="confirmUnlink = true">
              {{ t('imPersonalAccount.unlink') }}
            </t-button>
            <t-button v-if="pairing || failed || linked !== undefined" variant="outline"
              :loading="pendingAction === 'status'" :disabled="pendingAction === 'issue'" @click="run('status')">
              {{ t('imPersonalAccount.checkStatus') }}
            </t-button>
          </template>
        </div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getIMPersonalAccount, issueIMPairingCode, unlinkIMPersonalAccount, type IMPairingCode } from '@/api/agent/imPersonalAccount'
import { useAuthStore } from '@/stores/auth'

type Action = 'status' | 'issue' | 'unlink'

const props = defineProps<{ channelId: string; enabled: boolean; websocket: boolean }>()
const { t } = useI18n()
const auth = useAuthStore()
const canIssue = computed(() => props.enabled && props.websocket)
const visible = ref(false)
const linked = ref<boolean>()
const pairing = ref<IMPairingCode>()
const pendingAction = ref<Action>()
const failed = ref(false)
const expired = ref(false)
const confirmUnlink = ref(false)
let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

function clearPairing() {
  clearTimeout(timer)
  pairing.value = undefined
}

function close() {
  request?.abort()
  request = undefined
  clearPairing()
  linked.value = undefined
  pendingAction.value = undefined
  failed.value = false
  expired.value = false
  confirmUnlink.value = false
  visible.value = false
}

function open() {
  visible.value = true
  void run('status')
}

async function run(action: Action) {
  if (!visible.value || pendingAction.value) return
  if (action === 'issue' && (!canIssue.value || linked.value !== false)) return
  if (action === 'unlink' && (!linked.value || !confirmUnlink.value)) return
  const current = new AbortController()
  request = current
  pendingAction.value = action
  failed.value = false
  if (action !== 'status') {
    expired.value = false
    clearPairing()
  }
  try {
    if (action === 'status') {
      const isLinked = await getIMPersonalAccount(props.channelId, current.signal)
      if (current.signal.aborted) return
      linked.value = isLinked
      if (isLinked) {
        clearPairing()
        expired.value = false
      }
    } else if (action === 'unlink') {
      await unlinkIMPersonalAccount(props.channelId, current.signal)
      if (current.signal.aborted) return
      linked.value = false
      confirmUnlink.value = false
    } else {
      const issued = await issueIMPairingCode(props.channelId, current.signal)
      if (current.signal.aborted || !canIssue.value) return
      const remaining = Date.parse(issued.expires_at) - Date.now()
      if (!Number.isFinite(remaining) || remaining <= 0) {
        expired.value = true
        return
      }
      pairing.value = issued
      timer = setTimeout(() => {
        clearPairing()
        expired.value = true
      }, Math.min(600_000, remaining))
    }
  } catch {
    if (!current.signal.aborted) failed.value = true
  } finally {
    if (!current.signal.aborted) {
      request = undefined
      pendingAction.value = undefined
    }
  }
}

watch(() => [auth.isLoggedIn, auth.currentUserId, auth.effectiveTenantId, props.channelId], close, { flush: 'sync' })
watch(canIssue, (allowed) => {
  if (allowed) return
  clearPairing()
  expired.value = false
  if (pendingAction.value === 'issue') {
    request?.abort()
    request = undefined
    pendingAction.value = undefined
  }
}, { flush: 'sync' })
onBeforeUnmount(close)
</script>

<style scoped lang="less">
.im-personal-account {
  margin-bottom: 12px;
}

.im-personal-account-panel {
  display: grid;
  gap: 12px;
  min-width: 0;
}

.im-personal-account-panel p {
  margin: 0;
}

.im-personal-account-command {
  padding: 10px 12px;
  border-radius: 6px;
  background: var(--td-bg-color-secondarycontainer);
  overflow-wrap: anywhere;
  user-select: all;
}

.im-personal-account-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
