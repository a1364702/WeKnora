import { onScopeDispose } from 'vue'

const CHECK_INTERVAL_MS = 60_000
const WAKE_DELAY_MS = 500

/** 在当前 Vue 作用域内合并网页唤醒和前台核对。首次加载、请求去重和取消由调用方负责。 */
export function usePageRecovery(refresh: () => void) {
  if (typeof window === 'undefined' || typeof document === 'undefined') return

  let timer: ReturnType<typeof setTimeout> | undefined

  function schedule(delay: number) {
    clearTimeout(timer)
    if (document.hidden) return

    timer = setTimeout(() => {
      if (document.hidden || window.navigator?.onLine === false) return
      schedule(CHECK_INTERVAL_MS)
      refresh()
    }, delay)
  }

  // 恢复网络、切回前台和从往返缓存恢复可能连续发生，共用一次延迟核对。
  function wake() {
    schedule(WAKE_DELAY_MS)
  }

  function onPageShow(event: PageTransitionEvent) {
    if (event.persisted) wake()
  }

  window.addEventListener('online', wake)
  window.addEventListener('pageshow', onPageShow)
  document.addEventListener('visibilitychange', wake)
  schedule(CHECK_INTERVAL_MS)

  onScopeDispose(() => {
    clearTimeout(timer)
    window.removeEventListener('online', wake)
    window.removeEventListener('pageshow', onPageShow)
    document.removeEventListener('visibilitychange', wake)
  })
}
