/// <reference types="node" />

import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import { effectScope } from 'vue'
import { usePageRecovery } from './usePageRecovery'

function setup(t: TestContext) {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const window = Object.assign(new EventTarget(), { navigator: { onLine: true } })
  const document = Object.assign(new EventTarget(), { hidden: false })
  Object.assign(globalThis, { window, document })
  const scope = effectScope()
  const refresh = t.mock.fn()
  scope.run(() => usePageRecovery(refresh))
  t.after(() => {
    scope.stop()
    Reflect.deleteProperty(globalThis, 'window')
    Reflect.deleteProperty(globalThis, 'document')
  })
  return { window, document, scope, refresh }
}

test('无 DOM 时不启动核对', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const refresh = t.mock.fn()
  usePageRecovery(refresh)
  t.mock.timers.tick(60_000)
  assert.equal(refresh.mock.callCount(), 0)
})

test('普通首屏不触发，恢复可见、联网和往返缓存恢复合并核对', t => {
  const { window, document, refresh } = setup(t)
  const show = (persisted: boolean) => window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted }))
  show(false)
  t.mock.timers.tick(1_000)
  assert.equal(refresh.mock.callCount(), 0)

  document.hidden = true
  document.dispatchEvent(new Event('visibilitychange'))
  window.dispatchEvent(new Event('online'))
  t.mock.timers.tick(60_000)
  assert.equal(refresh.mock.callCount(), 0)

  document.hidden = false
  document.dispatchEvent(new Event('visibilitychange'))
  t.mock.timers.tick(500)
  assert.equal(refresh.mock.callCount(), 1)

  window.dispatchEvent(new Event('online'))
  t.mock.timers.tick(300)
  show(true)
  t.mock.timers.tick(300)
  assert.equal(refresh.mock.callCount(), 1)
  t.mock.timers.tick(200)
  assert.equal(refresh.mock.callCount(), 2)
})

test('只在前台联网时周期核对，离开作用域取消待执行的唤醒并解除监听', t => {
  const { window, document, scope, refresh } = setup(t)
  t.mock.timers.tick(59_999)
  assert.equal(refresh.mock.callCount(), 0)
  t.mock.timers.tick(1)
  assert.equal(refresh.mock.callCount(), 1)
  window.navigator.onLine = false
  t.mock.timers.tick(60_000)
  assert.equal(refresh.mock.callCount(), 1)
  window.navigator.onLine = true
  window.dispatchEvent(new Event('online'))
  t.mock.timers.tick(500)
  assert.equal(refresh.mock.callCount(), 2)
  t.mock.timers.tick(60_000)
  assert.equal(refresh.mock.callCount(), 3)

  window.dispatchEvent(new Event('online'))
  scope.stop()
  t.mock.timers.tick(500)
  window.dispatchEvent(new Event('online'))
  window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true }))
  document.dispatchEvent(new Event('visibilitychange'))
  t.mock.timers.tick(60_000)
  assert.equal(refresh.mock.callCount(), 3)
})
