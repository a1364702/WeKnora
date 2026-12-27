import { onScopeDispose } from 'vue'
import {
  ResourceAction,
  ResourceChangedSchema,
  type ResourceChanged,
  type ResourceRef,
} from '../gen/weknora/common/v1/resource_pb'
import { realtime } from './dispatcher'

type ResourceHandler = (resource: ResourceRef, signal: AbortSignal) => void | Promise<void>

export interface ResourceHandlers {
  /** 连接就绪及重连时读取当前状态，异步写回前应核对 signal。 */
  initialize?: (signal: AbortSignal) => void | Promise<void>
  /** 新建后按引用读取当前可见内容。 */
  created?: ResourceHandler
  /** 字段列表为空时应刷新完整资源。 */
  updated?: (resource: ResourceRef, fields: readonly string[], signal: AbortSignal) => void | Promise<void>
  /** 删除版本可用于拦截迟到的查询结果。 */
  deleted?: ResourceHandler
  /** 仅适用于 ID 不复用且能拦截旧快照的资源，断线前立即登记删除事实。 */
  immediateDelete?: boolean
}

/** 仅注册本地监听。默认等快照结束再处理变化，允许按资源显式提前处理删除。 */
export function useResourceSync(resourceType: string, handlers: ResourceHandlers) {
  const lifetime = new AbortController()
  let signal: AbortSignal | undefined
  let initialization: Promise<void> | undefined

  async function onReady(connection: AbortSignal) {
    const current = AbortSignal.any([connection, lifetime.signal])
    signal = current
    if (!handlers.initialize) return

    // onReady 将查询异常交给分发器处理，同时释放等待中的资源变化。
    let resume!: () => void
    initialization = new Promise<void>(resolve => { resume = resolve })
    try {
      await handlers.initialize(current)
    } finally {
      resume()
      if (signal === current) initialization = undefined
    }
  }

  async function onChange(change: ResourceChanged) {
    const current = signal
    const resource = change.resource
    if (!current || current.aborted || change.resourceType !== resourceType) return
    if (!resource?.id || resource.version < 0n) return

    if (initialization && !(handlers.immediateDelete && change.action === ResourceAction.DELETED)) {
      await initialization
    }
    if (current.aborted) return

    switch (change.action) {
      case ResourceAction.CREATED:
        return handlers.created?.(resource, current)
      case ResourceAction.UPDATED:
        return handlers.updated?.(resource, change.changedFields, current)
      case ResourceAction.DELETED:
        return handlers.deleted?.(resource, current)
    }
  }

  const offChange = realtime.on(ResourceChangedSchema, onChange)
  const offReady = realtime.onReady(onReady)

  function dispose() {
    lifetime.abort()
    offReady()
    offChange()
  }

  onScopeDispose(dispose)
  return dispose
}
