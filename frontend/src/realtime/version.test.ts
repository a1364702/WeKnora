/// <reference types="node" />

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { isNewerVersion, resourceVersion } from './version'

test('缺少版本或版本为 0 时始终回查，负版本无效', () => {
  assert.equal(isNewerVersion(resourceVersion({}), 5n), true)
  assert.equal(isNewerVersion(0n, 0n), true)
  assert.equal(isNewerVersion(-1n, -2n), false)
})

test('正版本必须大于当前版本', () => {
  const current = resourceVersion({ version: '9007199254740993' })
  assert.equal(isNewerVersion(9007199254740992n, current), false)
  assert.equal(isNewerVersion(9007199254740993n, current), false)
  assert.equal(isNewerVersion(9007199254740994n, current), true)
})
