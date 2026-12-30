import { onScopeDispose, ref, watch } from 'vue'
import { useRouter, type Router } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import type { createSessions } from '@/api/chat/index'
import { useAuthStore } from '@/stores/auth'
import { isRequestCanceled } from '@/utils/requestContext'
import { makeSteerClientId } from '@/utils/steerId'
import { notifySessionMutation } from '@/components/sessionMutations'

/** 每个普通网页创建入口只保留当前意图。比较值和文件引用仅用于页内重试，不写入存储。 */
export function useWebSessionCreate() {
  const router = useRouter()
  const auth = useAuthStore()
  const { t } = useI18n()
  const creating = ref(false)
  let pending: {
    /** 当前页提交时的比较值；文件按引用比较，不读取内容。 */
    intent: readonly unknown[]
    /** 只供该意图重试的 UUID，不作为首问请求号。 */
    id: string
  } | undefined

  function reset() {
    pending = undefined
    creating.value = false
  }

  watch([router.currentRoute, () => auth.workspaceContext], reset, { flush: 'sync' })
  onScopeDispose(reset)

  async function create(
    intent: readonly unknown[],
    request: (id: string) => ReturnType<typeof createSessions>,
    navigate: (sessionId: string) => ReturnType<Router['push']>,
  ) {
    const context = auth.workspaceContext
    if (!context || context.signal.aborted) return
    const previous = pending
    const sameIntent = previous && previous.intent.length === intent.length
      && intent.every((value, index) => value === previous.intent[index])
    if (sameIntent && creating.value) return

    const operation = sameIntent ? previous : { intent, id: makeSteerClientId() }
    pending = operation
    creating.value = true
    try {
      const { data } = await request(operation.id)
      if (context.signal.aborted || context !== auth.workspaceContext) return
      // 离开页面后回执仍可补齐同一空间的侧栏，但不能接管新页面或新草稿。
      if (data?.id) notifySessionMutation({ sessionId: data.id, created: data })
      if (operation !== pending) return
      if (!data?.id) {
        MessagePlugin.error(t('createChat.messages.createFailed'))
      } else if (!(await navigate(data.id))) {
        // 成功后直到页面切换都不再接收同一意图，避免重复交接首问。
        return
      }
    } catch (error) {
      if (operation === pending && !isRequestCanceled(error)) {
        MessagePlugin.error(t('createChat.messages.createError'))
      }
    }
    if (operation === pending) creating.value = false
  }

  return { create, creating, reset }
}
