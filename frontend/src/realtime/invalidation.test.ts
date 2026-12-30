/// <reference types="node" />

import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { test } from 'node:test'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack, type Any } from '@bufbuild/protobuf/wkt'
import { effectScope } from 'vue'
import { AccessChangedSchema, EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { SessionInfoKeySchema } from '../gen/weknora/session/v1/session_pb'
import { InvalidationSchema } from '../gen/weknora/sync/v1/invalidation_pb'
import { realtime } from './dispatcher'
import { useInvalidation } from './invalidation'

const sessionKey = anyPack(SessionInfoKeySchema, create(SessionInfoKeySchema, { sessionId: 's7' }))

function send(eventId: string, version = 1n, target: Any | null = sessionKey) {
  const notice = create(InvalidationSchema, { target: target ?? undefined, version })
  realtime.dispatch(toBinary(EventSchema, create(EventSchema, {
    eventId, payload: anyPack(InvalidationSchema, notice),
  })))
}

test('只分发匹配的完整 Key，初始化后按原精度交付版本', async t => {
  const scope = effectScope()
  t.after(() => { scope.stop(); realtime.setReady(false) })
  const received: string[] = []
  let finish!: () => void
  const snapshot = new Promise<void>(resolve => { finish = resolve })

  realtime.setReady(true)
  scope.run(() => useInvalidation(SessionInfoKeySchema, {
    async initialize() {
      await snapshot
      received.push('snapshot')
    },
    invalidate(key, version) { received.push(`${key.sessionId}:${version}`) },
  }))

  send('c1')
  send('c1')
  send('unrelated', 1n, anyPack(AccessChangedSchema, create(AccessChangedSchema)))
  send('missing', 1n, null)
  send('broken', 1n, { ...sessionKey, value: Uint8Array.of(10, 3) })
  send('c2', 9007199254740993n)
  await setImmediate()
  assert.deepEqual(received, [])
  finish()
  await setImmediate()
  assert.deepEqual(received, ['snapshot', 's7:1', 's7:9007199254740993'])
})

test('无版本通知逐条分发，负版本通知丢弃', async t => {
  const scope = effectScope()
  t.after(() => { scope.stop(); realtime.setReady(false) })
  const received: bigint[] = []
  scope.run(() => useInvalidation(SessionInfoKeySchema, {
    invalidate(_key, version) { received.push(version) },
  }))

  realtime.setReady(true)
  send('v1', 0n)
  send('v2', -1n)
  send('v3', 0n)
  await setImmediate()
  assert.deepEqual(received, [0n, 0n])
})

test('断线丢弃上次初始化期间的变化，重连重新初始化，销毁解除监听', async t => {
  const scope = effectScope()
  t.after(() => { scope.stop(); realtime.setReady(false) })
  const signals: AbortSignal[] = []
  let finish!: () => void
  const snapshot = new Promise<void>(resolve => { finish = resolve })
  let calls = 0
  scope.run(() => useInvalidation(SessionInfoKeySchema, {
    initialize(signal) {
      signals.push(signal)
      if (signals.length === 1) return snapshot
    },
    invalidate() { calls++ },
  }))

  realtime.setReady(true)
  send('old')
  realtime.setReady(false)
  realtime.setReady(true)
  finish()
  send('new')
  await setImmediate()
  assert.equal(signals[0].aborted, true)
  assert.equal(signals[1].aborted, false)
  assert.equal(calls, 1)

  scope.stop()
  realtime.setReady(false)
  realtime.setReady(true)
  send('closed')
  await setImmediate()
  assert.equal(signals[1].aborted, true)
  assert.equal(signals.length, 2)
  assert.equal(calls, 1)
})
