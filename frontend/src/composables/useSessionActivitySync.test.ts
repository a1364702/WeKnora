import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack } from '@bufbuild/protobuf/wkt'
import * as vue from 'vue'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import * as session from '../gen/weknora/session/v1/session_pb'
import { Dispatcher } from '../realtime/dispatcher'
import { createSessionActivityState, type SessionActivity } from '../stores/sessionActivityState'
import { fixture } from '../test-utils/vueFixture'

const { SessionRunStateSchema, SessionRunStatus } = session

function setup(t: TestContext) {
  const entries = vue.reactive<Record<string, SessionActivity>>({})
  const activity = createSessionActivityState(entries, async () => [])
  const realtime = new Dispatcher()
  const { useSessionActivitySync } = fixture(t).evaluate(
    readFileSync(new URL('./useSessionActivitySync.ts', import.meta.url), 'utf8'),
    {
      vue,
      '@/realtime/dispatcher': { realtime },
      '@/gen/weknora/session/v1/session_pb': session,
      '@/stores/sessionActivity': { useSessionActivityStore: () => ({ entries, ...activity }) },
    },
  )
  const scope = vue.effectScope()
  scope.run(useSessionActivitySync)
  t.after(() => scope.stop())

  let eventId = 0
  function push(sessionId: string, assistantMessageId: string, status: session.SessionRunStatus) {
    const state = create(SessionRunStateSchema, { sessionId, assistantMessageId, status })
    realtime.dispatch(toBinary(EventSchema, create(EventSchema, {
      eventId: String(++eventId), payload: anyPack(SessionRunStateSchema, state),
    })))
  }
  return { entries, activity, push, realtime }
}

test('重连立即核对漏掉结束通知的会话，保留正在接流的标记', async t => {
  const { entries, activity, realtime } = setup(t)
  realtime.setReady(true)
  realtime.setReady(false)
  activity.update('A', true, 'old', true)
  activity.update('B', true, 'live')
  realtime.setReady(true)
  await vue.nextTick()
  assert.equal(entries.A, undefined)
  assert.equal(entries.B.messageId, 'live')
})

test('取消只清除同一会话同一轮的侧栏标记，重复通知不影响下一轮', t => {
  const { entries, push } = setup(t)
  push('A', 'first', SessionRunStatus.RUNNING)
  push('B', 'other', SessionRunStatus.RUNNING)
  assert.equal(entries.A.detached, true)
  push('A', 'first', SessionRunStatus.CANCELLED)
  assert.equal('A' in entries, false)
  assert.equal(entries.B.messageId, 'other')

  push('A', 'next', SessionRunStatus.RUNNING)
  push('A', 'first', SessionRunStatus.CANCELLED)
  push('A', '', SessionRunStatus.CANCELLED)
  assert.equal(entries.A.messageId, 'next')
})

test('本地提交和接流期间忽略旧轮取消，当前轮取消立即清除标记', t => {
  const { entries, activity, push } = setup(t)
  activity.update('A', true)
  push('A', 'old', SessionRunStatus.CANCELLED)
  assert.equal(entries.A.messageId, '')

  activity.update('A', true, 'current')
  push('A', 'old', SessionRunStatus.CANCELLED)
  assert.equal(entries.A.messageId, 'current')
  push('A', 'current', SessionRunStatus.CANCELLED)
  assert.equal(entries.A, undefined)
})
