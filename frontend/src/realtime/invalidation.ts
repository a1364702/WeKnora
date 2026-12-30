import { onScopeDispose } from 'vue'
import type { DescMessage, MessageShape } from '@bufbuild/protobuf'
import { anyUnpack } from '@bufbuild/protobuf/wkt'
import { InvalidationSchema, type Invalidation } from '../gen/weknora/sync/v1/invalidation_pb'
import { realtime } from './dispatcher'

interface InvalidationHandlers<S extends DescMessage> {
  /** 连接就绪及重连时读取当前状态，异步写回前应核对 signal。 */
  initialize?: (signal: AbortSignal) => void | Promise<void>
  /** 业务校验 Key 的字段并按当前权限回查，版本为 0 时不能按旧版本跳过。 */
  invalidate: (key: MessageShape<S>, version: bigint, signal: AbortSignal) => void | Promise<void>
}

/** 按业务 Key 的生成类型订阅失效通知。只在同一轮连接的初始化结束后分发。 */
export function useInvalidation<S extends DescMessage>(schema: S, handlers: InvalidationHandlers<S>) {
  const lifetime = new AbortController()
  let signal: AbortSignal | undefined
  let initialization: Promise<void> | undefined

  async function onReady(connection: AbortSignal) {
    const current = AbortSignal.any([connection, lifetime.signal])
    signal = current
    if (!handlers.initialize) return

    // 初始化异常交给分发器处理，同时释放等待中的失效通知。
    let resume!: () => void
    initialization = new Promise<void>(resolve => { resume = resolve })
    try {
      await handlers.initialize(current)
    } finally {
      resume()
      if (signal === current) initialization = undefined
    }
  }

  async function onInvalidation({ target, version }: Invalidation) {
    const current = signal
    if (!current || current.aborted || !target || version < 0n) return
    let key: MessageShape<S> | undefined
    try {
      key = anyUnpack(target, schema)
    } catch {
      // 外层通知有效时，内层 Key 仍可能是损坏的二进制数据。
      return
    }
    if (!key) return
    if (initialization) await initialization
    if (current.aborted) return
    return handlers.invalidate(key, version, current)
  }

  const offChange = realtime.on(InvalidationSchema, onInvalidation)
  const offReady = realtime.onReady(onReady)

  function dispose() {
    lifetime.abort()
    offReady()
    offChange()
  }

  onScopeDispose(dispose)
  return dispose
}
