import { createMutableRegistry, fromBinary, type DescMessage, type Message, type MessageShape } from '@bufbuild/protobuf'
import { anyUnpack } from '@bufbuild/protobuf/wkt'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'

const MAX_SEEN_EVENTS = 1024

/** 每个实例独立管理已登记的消息类型、监听器和当前登录的去重记录。 */
export class Dispatcher {
  private readonly registry = createMutableRegistry()
  private readonly handlers = new Map<string, Set<(message: Message) => void>>()
  private readonly seen = new Set<string>()
  private readonly readyListeners = new Set<(signal: AbortSignal) => void>()
  private connection: AbortController | undefined

  /** 按消息全名登记，每次登记都可单独解除。 */
  on<S extends DescMessage>(schema: S, handler: (message: MessageShape<S>) => void): () => void {
    const { typeName } = schema
    let listeners = this.handlers.get(typeName)
    if (!listeners) {
      listeners = new Set()
      this.handlers.set(typeName, listeners)
      this.registry.add(schema)
    }

    const listener = (message: Message) => handler(message as MessageShape<S>)
    listeners.add(listener)
    return () => {
      if (!listeners.delete(listener) || listeners.size) return
      this.handlers.delete(typeName)
      this.registry.remove(schema)
    }
  }

  /** 只解包有监听器的类型。未知消息和损坏的帧不占用事件编号。 */
  dispatch(bytes: Uint8Array): void {
    let eventId: string
    let message: Message | undefined
    try {
      const event = fromBinary(EventSchema, bytes)
      eventId = event.eventId
      if (!eventId || !event.payload || this.seen.has(eventId)) return
      message = anyUnpack(event.payload, this.registry)
    } catch {
      return
    }
    if (!message) return

    this.seen.add(eventId)
    if (this.seen.size > MAX_SEEN_EVENTS) this.seen.delete(this.seen.values().next().value!)

    const listeners = this.handlers.get(message.$typeName)!
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) void invoke(listener, message)
    }
  }

  /** 登录切换时清空编号，保留页面已登记的监听器。 */
  clearSeen(): void {
    this.seen.clear()
  }

  /** 已连接时立即调用，重连成功后再次调用。每轮共享的信号在离线时取消。 */
  onReady(callback: (signal: AbortSignal) => void): () => void {
    const listener = (signal: AbortSignal) => callback(signal)
    this.readyListeners.add(listener)
    if (this.connection) void invoke(listener, this.connection.signal)
    return () => { this.readyListeners.delete(listener) }
  }

  /** 由连接持有方通知状态，重复通知不触发同步。 */
  setReady(ready: boolean): void {
    if (ready === !!this.connection) return
    if (!ready) {
      const previous = this.connection
      this.connection = undefined
      previous?.abort()
      return
    }

    this.connection = new AbortController()
    const { signal } = this.connection
    for (const listener of [...this.readyListeners]) {
      if (signal.aborted) break
      if (this.readyListeners.has(listener)) void invoke(listener, signal)
    }
  }
}

// 同步调用各监听器，单独接住抛错和异步失败，避免阻塞其他监听器。
async function invoke<T>(callback: (value: T) => unknown, value: T) {
  try {
    await callback(value)
  } catch (error) {
    console.error('[realtime] 监听器执行失败', error)
  }
}

/** 网页连接和各业务模块共用的分发器。 */
export const realtime = new Dispatcher()
