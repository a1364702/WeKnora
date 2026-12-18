/// <reference types="node" />

import assert from 'node:assert/strict'
import test from 'node:test'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack, TimestampSchema, type Any, type Timestamp } from '@bufbuild/protobuf/wkt'
import { AccessChangedSchema, EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { Dispatcher } from './dispatcher'

function frame(eventId: string, payload?: Any) {
  return toBinary(EventSchema, create(EventSchema, { eventId, payload }))
}

const change = anyPack(AccessChangedSchema, create(AccessChangedSchema))
const time = anyPack(TimestampSchema, create(TimestampSchema, { seconds: 42n }))

test('按 Any 的完整消息名分发，自定义前缀和多个监听器共用一次解包', () => {
  const dispatcher = new Dispatcher()
  const messages: Timestamp[] = []
  dispatcher.on(TimestampSchema, message => messages.push(message))
  dispatcher.on(TimestampSchema, message => messages.push(message))
  let changes = 0
  dispatcher.on(AccessChangedSchema, () => changes++)

  dispatcher.dispatch(frame('1', { ...time, typeUrl: `example.org/types/${TimestampSchema.typeName}` }))
  assert.equal(messages.length, 2)
  assert.equal(messages[0].seconds, 42n)
  assert.equal(messages[0], messages[1])
  assert.equal(changes, 0)
})

test('未知类型、缺失字段和损坏的事件或消息均不影响后续投递', () => {
  const dispatcher = new Dispatcher()
  let calls = 0
  dispatcher.on(TimestampSchema, () => calls++)
  dispatcher.dispatch(Uint8Array.of(0xff))
  dispatcher.dispatch(frame('1'))
  dispatcher.dispatch(frame('', time))
  dispatcher.dispatch(frame('1', change))
  dispatcher.dispatch(frame('1', { ...time, typeUrl: 'invalid/' }))
  dispatcher.dispatch(frame('1', { ...time, value: Uint8Array.of(0xff) }))
  assert.equal(calls, 0)
  dispatcher.dispatch(frame('1', time))
  assert.equal(calls, 1)
})

test('重复登记可独立解除，最后一次解除后停止解包，旧解除函数不影响重新登记', () => {
  const dispatcher = new Dispatcher()
  let calls = 0
  const handler = () => calls++
  const first = dispatcher.on(AccessChangedSchema, handler)
  const second = dispatcher.on(AccessChangedSchema, handler)
  first()
  first()
  dispatcher.dispatch(frame('1', change))
  assert.equal(calls, 1)
  second()
  dispatcher.dispatch(frame('2', change))
  assert.equal(calls, 1)
  dispatcher.on(AccessChangedSchema, handler)
  second()
  dispatcher.dispatch(frame('2', change))
  assert.equal(calls, 2)
})

test('事件编号按实例去重，重连保留，容量有界，登录切换可清空', () => {
  const dispatcher = new Dispatcher()
  const other = new Dispatcher()
  let calls = 0
  dispatcher.on(AccessChangedSchema, () => calls++)
  other.on(AccessChangedSchema, () => calls++)
  const first = frame('0', change)
  dispatcher.setReady(true)
  dispatcher.dispatch(first)
  dispatcher.setReady(false)
  dispatcher.setReady(true)
  dispatcher.dispatch(first)
  assert.equal(calls, 1)
  other.dispatch(first)
  assert.equal(calls, 2)
  const capacity = 1024
  for (let i = 1; i <= capacity; i++) dispatcher.dispatch(frame(String(i), change))
  dispatcher.dispatch(first)
  assert.equal(calls, capacity + 3)
  dispatcher.clearSeen()
  dispatcher.dispatch(first)
  assert.equal(calls, capacity + 4)
})

test('就绪时立即通知，重复状态不触发，重连只通知仍在监听的回调', () => {
  const dispatcher = new Dispatcher()
  const calls: string[] = []
  const off = dispatcher.onReady(() => calls.push('early'))
  assert.equal(calls.length, 0)
  dispatcher.setReady(true)
  dispatcher.onReady(() => calls.push('late'))
  dispatcher.setReady(true)
  assert.deepEqual(calls, ['early', 'late'])
  off()
  off()
  dispatcher.setReady(false)
  dispatcher.setReady(false)
  dispatcher.setReady(true)
  assert.deepEqual(calls, ['early', 'late', 'late'])
})

test('同一轮连接共享信号，离线同步取消，重连产生新信号', () => {
  const dispatcher = new Dispatcher()
  const signals: AbortSignal[] = []
  dispatcher.onReady(signal => signals.push(signal))
  dispatcher.setReady(true)
  dispatcher.onReady(signal => signals.push(signal))
  assert.equal(signals[0], signals[1])
  assert.equal(signals[0].aborted, false)
  dispatcher.setReady(false)
  assert.equal(signals[0].aborted, true)
  dispatcher.setReady(true)
  assert.notEqual(signals[2], signals[0])
  assert.equal(signals[2].aborted, false)
})

test('通知期间新登记只立即调用一次，离线后停止本轮通知', () => {
  const dispatcher = new Dispatcher()
  const calls: string[] = []
  dispatcher.onReady(() => dispatcher.onReady(() => calls.push('new')))
  dispatcher.onReady(() => dispatcher.setReady(false))
  dispatcher.onReady(() => calls.push('expired'))
  dispatcher.setReady(true)
  assert.deepEqual(calls, ['new'])
})

test('同步异常和异步失败不影响后续消息和就绪回调', async t => {
  const errors = t.mock.method(console, 'error', () => {})
  const dispatcher = new Dispatcher()
  const fail = () => { throw new Error('sync') }
  const reject = async () => { throw new Error('async') }
  const calls: string[] = []
  dispatcher.on(AccessChangedSchema, fail)
  dispatcher.on(AccessChangedSchema, reject)
  dispatcher.on(AccessChangedSchema, () => calls.push('message'))
  dispatcher.onReady(fail)
  dispatcher.onReady(reject)
  dispatcher.onReady(() => calls.push('ready'))
  dispatcher.setReady(true)
  dispatcher.dispatch(frame('1', change))
  assert.deepEqual(calls, ['ready', 'message'])
  await Promise.resolve()
  assert.equal(errors.mock.callCount(), 4)
})
