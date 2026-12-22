import { onScopeDispose } from 'vue'

/** 同一轮通知共用一次读取。读取期间又有变化时，丢弃过期结果并补读。 */
export function useResourceRefresh(
  lifetime: AbortSignal,
  read: (signal: AbortSignal, stale: () => boolean) => Promise<void>,
) {
  let active: AbortController | undefined
  let running: Promise<void> | undefined
  let pending = false

  function cancel() {
    active?.abort()
    active = undefined
    running = undefined
  }

  async function drain(controller: AbortController) {
    const signal = AbortSignal.any([lifetime, controller.signal])
    try {
      await Promise.resolve()
      do {
        if (signal.aborted) return
        pending = false
        await read(signal, () => pending || signal.aborted)
      } while (pending)
    } finally {
      if (active === controller) {
        active = undefined
        running = undefined
      }
    }
  }

  function refresh() {
    if (running) {
      pending = true
      return running
    }
    active = new AbortController()
    running = drain(active)
    return running
  }

  onScopeDispose(cancel)
  return {
    refresh,
    cancel,
    get running() {
      return running
    },
  }
}
