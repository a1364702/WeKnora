/// <reference types="node" />

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { setImmediate as flush } from 'node:timers/promises'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack } from '@bufbuild/protobuf/wkt'
import { CanceledError } from 'axios'
import * as pinia from 'pinia'
import * as vue from 'vue'
import { fixture } from '../test-utils/vueFixture'
import { ResourceAction, ResourceChangedSchema } from '../gen/weknora/common/v1/resource_pb'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { realtime } from '../realtime/dispatcher'
import type { WorkspaceContext } from '../utils/requestContext'
import type { SessionForGrouping } from './sessionGrouping'
import { createEmptyBucket, SIDEBAR_BUCKET_PAGE_SIZE } from './sessionSidebarBuckets'
import { useWebSessionList } from './useWebSessionList'

let eventId = 0

function change(action: ResourceAction, id: string, version: bigint) {
  const change = create(ResourceChangedSchema, {
    resourceType: 'session',
    resource: { id, version },
    action,
  })
  realtime.dispatch(
    toBinary(EventSchema, create(EventSchema, {
      eventId: String(++eventId),
      payload: anyPack(ResourceChangedSchema, change),
    })),
  )
}

function setup(t: TestContext, rows: SessionForGrouping[], connected = true) {
  const lifetime = vue.effectScope()
  const account = new AbortController()
  const context = { userId: 'user', tenantId: 7, signal: account.signal }
  let bucket = createEmptyBucket({ key: 'web', kind: 'web', apiSource: 'web', label: '聊天' })
  const pages: number[] = []
  const signals: AbortSignal[] = []
  const removed: string[] = []
  let hold: Promise<void> | undefined

  function holdNext() {
    let release!: () => void
    hold = new Promise<void>(resolve => {
      release = resolve
    })
    return release
  }

  realtime.setReady(connected)
  const view = lifetime.run(() => useWebSessionList(context, {
    bucket: () => bucket,
    async query(page, signal) {
      pages.push(page)
      signals.push(signal)
      const start = (page - 1) * SIDEBAR_BUCKET_PAGE_SIZE
      const result = {
        rows: rows.slice(start, start + SIDEBAR_BUCKET_PAGE_SIZE),
        total: rows.length,
      }
      const waiting = hold
      hold = undefined
      await waiting
      return result
    },
    install(next) { bucket = next },
    onDeleted(id) { removed.push(id) },
  }))!
  t.after(() => {
    lifetime.stop()
    realtime.setReady(false)
  })
  return {
    view,
    pages,
    signals,
    removed,
    account,
    lifetime,
    holdNext,
    get bucket() { return bucket },
  }
}

test('没有实时连接也能读列表，创建回执和前后到达的本机回声只占一行', async t => {
  const rows = [{ id: 'a', title: '原会话', version: '1' }]
  const f = setup(t, rows, false)
  await f.view.initial
  assert.deepEqual(f.bucket.items, rows)

  const receipt = { id: 'b', title: '', version: '1' }
  rows.unshift(receipt)
  await f.view.createdLocally(receipt)
  assert.equal(f.bucket.total, 2)

  realtime.setReady(true)
  await flush()
  const calls = f.pages.length
  change(ResourceAction.CREATED, 'b', 1n)
  await flush()
  assert.equal(f.pages.length, calls)

  rows.unshift({ id: 'c', title: '手动标题', version: '9007199254740993' })
  change(ResourceAction.UPDATED, 'c', 9007199254740993n)
  await flush()
  await f.view.createdLocally({ id: 'c', version: '1' })
  change(ResourceAction.UPDATED, 'c', 9007199254740992n)
  await flush()
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.total, 3)
  assert.equal(f.pages.length, calls + 1)
})

test('初始化期间的分支与更新按列表回查，取消置顶后采用服务端的新顺序和描述', async t => {
  const rows: SessionForGrouping[] = [{ id: 'a', version: '1' }]
  const f = setup(t, rows)
  const finish = f.holdNext()
  await flush()

  rows.unshift({ id: 'branch', parent_session_id: 'a', version: '2', is_pinned: true })
  change(ResourceAction.CREATED, 'branch', 1n)
  change(ResourceAction.UPDATED, 'branch', 2n)
  assert.deepEqual(f.pages, [1])
  finish()
  await flush()
  assert.deepEqual(f.pages, [1, 1])
  assert.deepEqual(f.bucket.items, rows)

  rows.push({
    ...rows.shift()!,
    is_pinned: false,
    pinned_at: null,
    version: '3',
    description: '编辑后的描述',
  })
  rows[0] = { id: 'a', version: '2', updated_at: '2026-12-21T13:00:00Z' }
  change(ResourceAction.UPDATED, 'branch', 3n)
  change(ResourceAction.UPDATED, 'a', 2n)
  await flush()
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.total, 2)
  assert.deepEqual(f.pages, [1, 1, 1])
})

test('置顶与活跃时间通知合并回查，内容版本相同时也采用最新排序', async t => {
  const rows: SessionForGrouping[] = [
    { id: 'a', version: '5' },
    { id: 'b', version: '2' },
  ]
  const f = setup(t, rows)
  await f.view.initial
  rows.reverse()
  rows[0] = { ...rows[0], is_pinned: true }
  rows[1] = { ...rows[1], updated_at: '2026-12-22T12:00:00Z' }
  change(ResourceAction.UPDATED, 'b', 0n)
  change(ResourceAction.UPDATED, 'a', 0n)
  await flush()
  assert.deepEqual(f.pages, [1, 1])
  assert.deepEqual(f.bucket.items, rows)

  rows[0] = { ...rows[0], is_pinned: false }
  change(ResourceAction.UPDATED, 'b', 0n)
  await flush()
  assert.deepEqual(f.pages, [1, 1, 1])
  assert.deepEqual(f.bucket.items, rows)
})

test('三页中置顶末行，合并跨页删除并拒绝迟到旧页，清空后不复活', async t => {
  const rows: SessionForGrouping[] = Array.from({ length: 61 }, (_, i) => ({
    id: String(i + 1),
    version: '1',
  }))
  const f = setup(t, rows)
  await f.view.initial
  await f.view.loadMore()
  await f.view.loadMore()

  rows.unshift({ ...rows.pop()!, is_pinned: true, pinned_at: '2026-12-21' })
  change(ResourceAction.UPDATED, '61', 0n)
  await flush()
  assert.deepEqual(f.bucket.items, rows)
  assert.deepEqual(f.pages, [1, 2, 3, 1, 2, 3])

  const release = f.holdNext()
  const stale = f.view.refresh()
  await flush()
  rows.splice(30, 1)
  rows.splice(29, 1)
  change(ResourceAction.DELETED, '29', 2n)
  change(ResourceAction.DELETED, '30', 2n)
  change(ResourceAction.DELETED, '30', 2n)
  release()
  await stale
  assert.deepEqual(f.removed, ['29', '30'])
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.page, 2)
  assert.equal(f.bucket.total, 59)
  assert.deepEqual(f.pages.slice(6), [1, 1, 2])

  for (const row of rows.splice(0)) change(ResourceAction.DELETED, row.id, 3n)
  await flush()
  await f.view.createdLocally({ id: '61', version: '1' })
  change(ResourceAction.CREATED, '61', 1n)
  assert.deepEqual(f.bucket.items, [])
  assert.equal(f.bucket.total, 0)
  assert.equal(f.bucket.page, 1)
  assert.equal(f.pages.length, 10)
})

test('续页未返回时移动排序边界，重新拉取后再放行旧响应', async t => {
  const rows = Array.from({ length: 31 }, (_, i) => ({ id: String(i), version: '1' }))
  const f = setup(t, rows)
  await f.view.initial
  const release = f.holdNext()
  const old = f.view.loadMore()
  await flush()

  rows.unshift({ ...rows.pop()!, version: '2' })
  change(ResourceAction.UPDATED, '30', 2n)
  await flush()
  assert.equal(f.signals[1].aborted, true)
  assert.deepEqual(f.bucket.items, rows)

  release()
  await old
  assert.deepEqual(f.bucket.items, rows)
  assert.deepEqual(f.pages, [1, 2, 1, 2])
})

test('重连替换离线前的列表和分页，租户切换后拒绝旧请求', async t => {
  const rows = Array.from({ length: 31 }, (_, i) => ({ id: String(i), version: '1' }))
  const f = setup(t, rows)
  await f.view.initial
  await f.view.loadMore()
  const release = f.holdNext()
  const old = f.view.refresh()
  await flush()

  realtime.setReady(false)
  rows.splice(0, rows.length, { id: 'fork', version: '1' })
  realtime.setReady(true)
  await flush()
  release()
  await old
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.page, 1)
  assert.equal(f.bucket.total, 1)

  const finish = f.holdNext()
  rows.unshift({ id: 'old-tenant', version: '1' })
  change(ResourceAction.CREATED, 'old-tenant', 1n)
  await flush()
  f.account.abort()
  f.lifetime.stop()
  finish()
  await flush()
  assert.equal(f.signals.at(-1)?.aborted, true)
  assert.deepEqual(f.bucket.items.map(row => row.id), ['fork'])
})

test('只安装当前空间的普通网页摘要，拒绝跨租户、其他账号和非网页回执', async t => {
  const valid = { id: 'web', user_id: 'user', tenant_id: 7, version: '1' }
  const others: SessionForGrouping[] = [
    { id: 'other', tenant_id: 8 },
    { id: 'private', user_id: 'other' },
    { id: 'assistant', kind: 'assistant' },
    { id: 'im', im_platform: 'wechat' },
    { id: 'embed', description: 'embed_channel:abc' },
    { id: 'api', user_id: 'api_tenant_key:7:key' },
  ]
  const f = setup(t, [valid, ...others])
  await f.view.initial
  for (const row of others) await f.view.createdLocally(row)
  assert.deepEqual(f.bucket.items, [valid])
  assert.deepEqual(f.pages, [1])
})

test('切回原空间和退出时同步清空会话、首问和预填内容', t => {
  const f = fixture(t)
  const workspace = () => ({ userId: 'u', tenantId: 7, signal: new AbortController().signal })
  const auth = vue.shallowReactive<{ workspaceContext?: WorkspaceContext }>({
    workspaceContext: workspace(),
  })
  const menu = f.evaluate(readFileSync(new URL('../stores/menu.ts', import.meta.url), 'utf8'), {
    vue,
    pinia,
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/deploymentCapabilities': {},
    '@/i18n': {
      __esModule: true,
      default: {
        global: {
          t: (key: string) => key,
          locale: vue.ref('zh'),
          messages: vue.ref({}),
        },
      },
    },
  })
  const store = menu.useMenuStore(pinia.createPinia())
  t.after(() => store.$dispose())

  for (const next of [workspace(), undefined]) {
    store.replaceSessions([{ id: 'a' }])
    store.changeIsFirstSession(true)
    store.changeFirstQuery('待发送', ['知识库'], '模型', ['图片'], ['附件'], { source: 'suggestion' })
    store.setPrefillQuery('预填')
    auth.workspaceContext = next

    assert.equal(store.menuArr[0].children.length, 0)
    assert.equal(store.isFirstSession, false)
    assert.equal(store.firstQuery, '')
    assert.equal(store.firstMentionedItems.length, 0)
    assert.equal(store.firstModelId, '')
    assert.equal(store.firstImageFiles.length, 0)
    assert.equal(store.firstAttachmentFiles.length, 0)
    assert.equal(store.firstQuestionOrigin, null)
    assert.equal(store.prefillQuery, '')
  }
})

test('改名只提交标题的原值和目标值，取消不发通知，冲突触发回查', async t => {
  const f = fixture(t)
  const put = t.mock.fn(async (_url: string, _body: unknown) => ({
    success: true,
    data: { title: '新标题', version: '3' },
  }))
  const api = f.evaluate(readFileSync(new URL('../api/chat/index.ts', import.meta.url), 'utf8'), {
    '../../utils/request': { put },
  })
  const mutations = f.evaluate(
    readFileSync(new URL('./sessionMutations.ts', import.meta.url), 'utf8'),
    { '@/api/chat': api },
  )
  const events: any[] = []
  f.window.addEventListener(mutations.SESSION_MUTATION_EVENT, e =>
    events.push((e as CustomEvent).detail),
  )

  const title = { old: '原标题', new: '新标题' }
  await mutations.renameSession('a', title)
  const [url, body] = put.mock.calls[0].arguments
  assert.equal(put.mock.calls[0].arguments.length, 2)
  assert.equal(url, '/api/v1/sessions/a')
  assert.deepEqual({ ...body as object }, { title })
  assert.equal(events[0].patch.version, '3')

  put.mock.mockImplementationOnce(async () => {
    throw new CanceledError()
  })
  await assert.rejects(mutations.renameSession('a', { old: '新标题', new: '未提交' }), CanceledError)
  assert.equal(events.length, 1)

  put.mock.mockImplementationOnce(async () => {
    throw { status: 409 }
  })
  await assert.rejects(mutations.renameSession('a', { old: '新标题', new: '冲突' }), { status: 409 })
  assert.deepEqual({ ...events[1] }, { sessionId: 'a' })

  const description = { old: '出行', new: '' }
  await api.updateSession('a', { title: { old: '新标题', new: '新标题' }, description })
  assert.deepEqual({ ...put.mock.calls.at(-1)!.arguments[1] as object }, { description })
})
