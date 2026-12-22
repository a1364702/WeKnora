import type { DescMessage, MessageShape } from '@bufbuild/protobuf'
import type { ServerPublicationContext } from 'centrifuge/build/protobuf'
import { onScopeDispose, ref, watch, watchEffect, type WatchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { realtime } from '@/realtime/dispatcher'
import { useAuthStore } from '@/stores/auth'
import { getApiBaseUrl } from '@/utils/api-base'
import { authStorageRevision, isEmbedPage } from '@/utils/authRefresh'
import { readRequestCredentials } from '@/utils/requestContext'

/** 随当前 Vue 作用域解除监听，也可提前手动解除。 */
export function useRealtimeEvent<S extends DescMessage>(schema: S, handler: (message: MessageShape<S>) => void) {
  const off = realtime.on(schema, handler)
  onScopeDispose(off)
  return off
}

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
    token.value = eligible ? readRequestCredentials()?.token ?? null : null
  }

  const onStorage = ({ key }: StorageEvent) => {
    if (!key || key === 'weknora_token' || key === 'weknora_user') syncToken()
  }

  const connect: WatchEffect = async (onCleanup) => {
    const jwt = token.value
    const userId = auth.currentUserId
    const tenantId = auth.workspaceContext?.tenantId
    if (!jwt || !userId) return

    let cancelled = false
    onCleanup(() => {
      cancelled = true
      realtime.setReady(false)
      if (!token.value || auth.currentUserId !== userId) realtime.clearSeen()
    })

    // 其他标签页可能已更换凭据，但 storage 事件还未送达。
    const isCurrent = () => {
      if (cancelled) return false
      syncToken()
      return token.value === jwt
        && auth.currentUserId === userId
        && auth.workspaceContext?.tenantId === tenantId
    }

    const { Centrifuge } = await import('centrifuge/build/protobuf')
    if (!isCurrent()) return

    const accountChannel = `account:${userId}`
    const tenantChannel = tenantId ? `${accountChannel}:tenant:${tenantId}` : undefined
    const onPublication = ({ channel, data }: ServerPublicationContext) => {
      if (channel !== accountChannel && channel !== tenantChannel) return
      if (!(data instanceof Uint8Array) || !isCurrent()) return
      realtime.dispatch(data)
    }
    const onConnected = () => {
      if (isCurrent()) realtime.setReady(true)
    }
    const onOffline = () => {
      if (!cancelled) realtime.setReady(false)
    }

    const client = new Centrifuge(endpoint)
    // 在首帧前设置 JWT，避免 SDK 调试日志输出带凭据的构造参数。
    client.setToken(jwt)
    if (tenantId) client.setData(new TextEncoder().encode(String(tenantId)))
    client.on('publication', onPublication)
    client.on('connected', onConnected)
    client.on('connecting', onOffline)
    client.on('disconnected', onOffline)
    onCleanup(() => {
      client.off('publication', onPublication)
      client.off('connected', onConnected)
      client.off('connecting', onOffline)
      client.off('disconnected', onOffline)
      client.disconnect()
    })
    client.connect()
  }

  watch(
    [
      () => auth.token,
      () => auth.currentUserId,
      () => auth.workspaceContext,
      () => route.fullPath,
      authStorageRevision,
    ],
    syncToken,
    { immediate: true },
  )
  // 换号时先撤销旧连接的就绪状态，避免新账号在本轮更新中触发旧同步。
  watchEffect(connect, { flush: 'sync' })
  window.addEventListener('storage', onStorage)
  onScopeDispose(() => {
    window.removeEventListener('storage', onStorage)
    realtime.clearSeen()
  })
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
