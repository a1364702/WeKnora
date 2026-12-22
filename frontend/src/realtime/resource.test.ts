/// <reference types="node" />

import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { test } from 'node:test'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack } from '@bufbuild/protobuf/wkt'
import { effectScope } from 'vue'
import { ResourceAction, ResourceChangedSchema } from '../gen/weknora/common/v1/resource_pb'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { realtime } from './dispatcher'
import { useResourceSync } from './resource'

function send(eventId: string, action: ResourceAction, resourceType = 'session', version = 9007199254740993n) {
  const change = create(ResourceChangedSchema, {
    resourceType, action,
    resource: { id: 's7', version },
    changedFields: action === ResourceAction.UPDATED ? ['title'] : [],
  })
  realtime.dispatch(toBinary(EventSchema, create(EventSchema, {
    eventId, payload: anyPack(ResourceChangedSchema, change),
  })))
}

test('资源监听按类型和动作分发，首次加载期间的变化在快照后处理', async t => {
  const scope = effectScope()
  t.after(() => { scope.stop(); realtime.setReady(false) })
  const received: string[] = []
  let finish!: () => void
  const snapshot = new Promise<void>(resolve => { finish = resolve })

  realtime.setReady(true)
  scope.run(() => useResourceSync('session', {
    async initialize() {
      await snapshot
      received.push('snapshot')
    },
    created(ref) { received.push(`create:${ref.id}`) },
    updated(ref, fields) { received.push(`update:${ref.version}:${fields.join(',')}`) },
    deleted(ref) { received.push(`delete:${ref.id}`) },
  }))

  send('c1', ResourceAction.CREATED)
  send('c1', ResourceAction.CREATED)
  send('c2', ResourceAction.UPDATED, 'document')
  send('c3', ResourceAction.UPDATED)
  send('c4', ResourceAction.UNSPECIFIED)
  await setImmediate()
  assert.deepEqual(received, [])
  finish()
  await setImmediate()
  send('c5', ResourceAction.DELETED)
  await setImmediate()
  assert.deepEqual(received, ['snapshot', 'create:s7', 'update:9007199254740993:title', 'delete:s7'])
})

test('无版本通知逐条分发，负版本通知丢弃', async t => {
  const scope = effectScope()
  t.after(() => { scope.stop(); realtime.setReady(false) })
  const received: bigint[] = []
  scope.run(() => useResourceSync('session', {
    updated(ref) { received.push(ref.version) },
  }))

  realtime.setReady(true)
  send('v1', ResourceAction.UPDATED, 'session', 0n)
  send('v2', ResourceAction.UPDATED, 'session', -1n)
  send('v3', ResourceAction.UPDATED, 'session', 0n)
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
  scope.run(() => useResourceSync('session', {
    initialize(signal) {
      signals.push(signal)
      if (signals.length === 1) return snapshot
    },
    created() { calls++ },
  }))

  realtime.setReady(true)
  send('old', ResourceAction.CREATED)
  realtime.setReady(false)
  realtime.setReady(true)
  finish()
  send('new', ResourceAction.CREATED)
  await setImmediate()
  assert.equal(signals[0].aborted, true)
  assert.equal(signals[1].aborted, false)
  assert.equal(calls, 1)

  scope.stop()
  realtime.setReady(false)
  realtime.setReady(true)
  send('closed', ResourceAction.CREATED)
  await setImmediate()
  assert.equal(signals[1].aborted, true)
  assert.equal(signals.length, 2)
  assert.equal(calls, 1)
})
