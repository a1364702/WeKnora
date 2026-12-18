import { onScopeDispose, ref, watch, watchEffect, type WatchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { getApiBaseUrl } from '@/utils/api-base'
import { authStorageRevision, isEmbedPage } from '@/utils/authRefresh'
import { readUserId, safeGetItem } from './preferenceStorage'

/** 由网页版 App 持有连接，凭据更换或组件卸载时停止旧客户端的重连。 */
export function useRealtime() {
  const endpoint = getRealtimeEndpoint()
  if (!endpoint) return

  const auth = useAuthStore()
  const route = useRoute()
  const token = ref<string | null>(null)

  // 其他标签页可轮换 JWT 或切换账号，旧页面只能跟随同一账号的凭据。
  const syncToken = () => {
    const eligible = auth.isLoggedIn
      && route.meta.requiresAuth === true
      && !route.hash.includes('oidc_result=')
      && auth.currentUserId === readUserId()
    token.value = eligible ? safeGetItem('weknora_token') : null
  }

  const onStorage = ({ key }: StorageEvent) => {
    if (!key || key === 'weknora_token' || key === 'weknora_user') syncToken()
  }

  const connect: WatchEffect = async (onCleanup) => {
    const jwt = token.value
    if (!jwt) return
    const userId = auth.currentUserId
    let cancelled = false
    onCleanup(() => { cancelled = true })

    const { Centrifuge } = await import('centrifuge/build/protobuf')
    if (cancelled) return

    // 加载期间其他标签页可能已更换凭据，storage 事件还未送达。
    syncToken()
    if (token.value !== jwt || auth.currentUserId !== userId) return

    const client = new Centrifuge(endpoint)
    // 在首帧前设置 JWT，避免 SDK 调试日志输出带凭据的构造参数。
    client.setToken(jwt)
    onCleanup(() => client.disconnect())
    client.connect()
  }

  watch(
    [() => auth.token, () => auth.currentUserId, () => route.fullPath, authStorageRevision],
    syncToken,
    { immediate: true },
  )
  watchEffect(connect)
  window.addEventListener('storage', onStorage)
  onScopeDispose(() => window.removeEventListener('storage', onStorage))
}

// Lite 网页也可连接。仅允许顶层网页把凭据发往同源服务。
function getRealtimeEndpoint() {
  if (window.top !== window || isEmbedPage() || (window as any).go?.main?.App || !window.WebSocket) return

  const { protocol, origin } = window.location
  if (protocol !== 'http:' && protocol !== 'https:') return

  const endpoint = new URL(`${getApiBaseUrl()}/api/v1/realtime/connect`, origin)
  if (endpoint.origin !== origin) return
  endpoint.protocol = protocol === 'https:' ? 'wss:' : 'ws:'
  return endpoint.href
}
