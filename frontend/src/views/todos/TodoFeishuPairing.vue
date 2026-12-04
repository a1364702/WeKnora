<template>
  <div class="todo-feishu">
    <t-button variant="outline" @click="visible = true">{{ t('todoFeishu.title') }}</t-button>
    <t-dialog :visible="visible" :header="t('todoFeishu.title')" :aria-label="t('todoFeishu.title')" role="dialog"
      aria-modal="true" :footer="false" width="min(480px, calc(100vw - 24px))" attach="body" @close="close">
      <div class="todo-feishu-panel">
        <p>{{ t('todoFeishu.instructions') }}</p>
        <div v-if="pairing" class="todo-feishu-command" role="status">
          <code>/todo-bind {{ pairing.code }}</code>
        </div>
        <p v-if="notice" role="status">{{ notice }}</p>
        <p v-if="failed" role="alert">{{ t('todoFeishu.failed') }}</p>
        <p v-if="confirmUnlink">{{ t('todoFeishu.unlinkPrompt') }}</p>
        <div class="todo-feishu-actions">
          <template v-if="confirmUnlink">
            <t-button variant="outline" :disabled="busy" @click="confirmUnlink = false">{{ t('common.cancel') }}</t-button>
            <t-button theme="danger" :loading="busy" @click="run('revoke')">{{ t('todoFeishu.unlink') }}</t-button>
          </template>
          <template v-else>
            <t-button theme="primary" :loading="busy" @click="run('issue')">{{ t('todoFeishu.issue') }}</t-button>
            <t-button variant="outline" :disabled="busy" @click="confirmUnlink = true">{{ t('todoFeishu.unlink') }}</t-button>
          </template>
        </div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { issueFeishuPairingCode, revokeFeishuLinks, type FeishuPairingCode } from '@/api/todoFeishu'

const { t } = useI18n()
const visible = ref(false)
const pairing = ref<FeishuPairingCode>()
const busy = ref(false)
const failed = ref(false)
const notice = ref('')
const confirmUnlink = ref(false)
let request: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined

function clearPairing() {
  clearTimeout(timer)
  pairing.value = undefined
}

function close() {
  request?.abort()
  clearPairing()
  busy.value = false
  failed.value = false
  confirmUnlink.value = false
  notice.value = ''
  visible.value = false
}

async function run(action: 'issue' | 'revoke') {
  if (busy.value) return
  const current = new AbortController()
  request = current
  busy.value = true
  failed.value = false
  notice.value = ''
  clearPairing()
  try {
    if (action === 'revoke') {
      await revokeFeishuLinks()
      if (current.signal.aborted) return
      confirmUnlink.value = false
      notice.value = t('todoFeishu.unlinked')
    } else {
      const issued = await issueFeishuPairingCode(current.signal)
      if (current.signal.aborted) return
      pairing.value = issued
      timer = setTimeout(() => {
        clearPairing()
        notice.value = t('todoFeishu.expired')
      }, Math.max(0, Math.min(600_000, Date.parse(issued.expires_at) - Date.now())))
    }
  } catch {
    if (!current.signal.aborted) failed.value = true
  } finally {
    if (!current.signal.aborted) busy.value = false
  }
}

onBeforeUnmount(close)
</script>

<style scoped lang="less">
.todo-feishu {
  margin-bottom: 12px;
}

.todo-feishu-panel {
  display: grid;
  gap: 12px;
  min-width: 0;
}

.todo-feishu-panel p {
  margin: 0;
}

.todo-feishu-command {
  padding: 10px 12px;
  border-radius: 6px;
  background: var(--td-bg-color-secondarycontainer);
  overflow-wrap: anywhere;
  user-select: all;
}

.todo-feishu-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
