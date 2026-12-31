/// <reference types="node" />

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { setImmediate as flush } from 'node:timers/promises'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack, type Any } from '@bufbuild/protobuf/wkt'
import { CanceledError } from 'axios'
import * as pinia from 'pinia'
import * as vue from 'vue'
import { fixture } from '../test-utils/vueFixture'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { SessionDeletedSchema, SessionInfoKeySchema } from '../gen/weknora/session/v1/session_pb'
import { InvalidationSchema } from '../gen/weknora/sync/v1/invalidation_pb'
import { realtime } from '../realtime/dispatcher'
import type { WorkspaceContext } from '../utils/requestContext'
import type { SessionForGrouping } from '../components/sessionGrouping'
import { createEmptyBucket, SIDEBAR_BUCKET_PAGE_SIZE } from '../components/sessionSidebarBuckets'
import { useWebSessionList } from './useWebSessionList'

let eventId = 0

function pushEvent(payload: Any) {
  realtime.dispatch(
    toBinary(EventSchema, create(EventSchema, {
      eventId: String(++eventId),
      payload,
    })),
  )
}

function pushInvalidation(sessionId: string, version: bigint) {
  pushEvent(anyPack(InvalidationSchema, create(InvalidationSchema, {
    target: anyPack(SessionInfoKeySchema, create(SessionInfoKeySchema, { sessionId })),
    version,
  })))
}

function pushDeleted(sessionId: string, version: bigint) {
  pushEvent(anyPack(SessionDeletedSchema, create(SessionDeletedSchema, { key: { sessionId }, version })))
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
    onDeleted(ids) { removed.push(...ids) },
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

test('缺少会话 ID 的通知不能触发整表回查或删除', async t => {
  const f = setup(t, [{ id: 'a', title: '原会话', version: '1' }])
  await f.view.initial
  const before = f.pages.length
  pushInvalidation('', 0n)
  pushDeleted(' ', 2n)
  pushEvent(anyPack(SessionDeletedSchema, create(SessionDeletedSchema, { version: 2n })))
  await flush()
  assert.equal(f.pages.length, before)
  assert.deepEqual(f.removed, [])
})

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
  pushInvalidation('b', 1n)
  await flush()
  assert.equal(f.pages.length, calls)

  rows.unshift({ id: 'c', title: '手动标题', version: '9007199254740993' })
  pushInvalidation('c', 9007199254740993n)
  await flush()
  await f.view.createdLocally({ id: 'c', version: '1' })
  pushInvalidation('c', 9007199254740992n)
  await flush()
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.total, 3)
  assert.equal(f.pages.length, calls + 1)
})

test('推送先到且回查在途，同版本创建和改名回执不补读，更高版本仍补读', async t => {
  const rows = [{ id: 'a', title: '旧', version: '1' }]
  const f = setup(t, rows)
  await f.view.initial
  rows.unshift({ id: 'b', title: '创建', version: '1' })
  rows[1] = { id: 'a', title: '新', version: '2' }
  const release = f.holdNext()
  pushInvalidation('b', 1n)
  pushInvalidation('a', 2n)
  await flush()
  const creation = f.view.createdLocally(rows[0])
  const rename = f.view.updatedLocally('a', { title: '新', version: '2' })
  assert.deepEqual(f.bucket.items.map(row => row.title), ['创建', '新'])
  release()
  await Promise.all([creation, rename])
  await f.view.updatedLocally('a', { title: '新', version: '2' })
  assert.deepEqual(f.pages, [1, 1])

  const finish = f.holdNext()
  rows[1] = { id: 'a', title: '三', version: '3' }
  pushInvalidation('a', 3n)
  await flush()
  rows[1] = { id: 'a', title: '四', version: '4' }
  const newer = f.view.updatedLocally('a', { title: '四', version: '4' })
  finish()
  await newer
  assert.deepEqual(f.pages, [1, 1, 1, 1])
  assert.deepEqual(f.bucket.items, rows)
})

test('本机删除离线也拦截旧页和迟到回执，失败的目标仍可出现', async t => {
  const rows = [{ id: 'a', version: '1' }, { id: 'b', version: '1' }]
  const f = setup(t, rows, false)
  await f.view.initial
  const release = f.holdNext()
  const old = f.view.refresh()
  await flush()
  f.view.beginDeletion(['a', 'b'])
  rows.splice(0)
  void f.view.finishDeletion(['a', 'b'], ['a', 'b'])
  release()
  await old
  await f.view.finishDeletion(['a'], ['a'])
  await f.view.createdLocally({ id: 'a', version: '1' })
  await f.view.updatedLocally('b', { version: '3' })
  assert.deepEqual(f.bucket.items, [])
  assert.deepEqual(f.removed, ['a', 'b'])
  assert.deepEqual(f.pages, [1, 1, 1])

  f.view.beginDeletion(['c'])
  await f.view.finishDeletion(['c'], [])
  rows.push({ id: 'c', version: '1' })
  await f.view.createdLocally(rows[0])
  assert.deepEqual(f.bucket.items, rows)
})

test('单删和批删重叠时，先失败的请求不能把另一请求的回声当成远端删除', async t => {
  const rows = [{ id: 'a', version: '1' }, { id: 'b', version: '1' }]
  const f = setup(t, rows)
  await f.view.initial
  f.view.beginDeletion(['a'])
  f.view.beginDeletion(['a', 'b'])
  rows.splice(0)
  pushDeleted('a', 2n)
  await f.view.finishDeletion(['a'], [])
  await f.view.createdLocally({ id: 'a', version: '3', title: '迟到的回执' })
  assert.deepEqual(f.removed, [])
  assert.deepEqual(f.pages, [1])

  await f.view.finishDeletion(['a', 'b'], ['a', 'b'])
  pushDeleted('b', 2n)
  await flush()
  assert.deepEqual(f.removed, ['a', 'b'])
  assert.deepEqual(f.bucket.items, [])
  assert.deepEqual(f.pages, [1, 1])
})

test('改名回查期间断线，仍通过 HTTP 校准；离线的无版本变更继续回查', async t => {
  const rows = [{ id: 'a', version: '1', title: '旧' }]
  const f = setup(t, rows)
  await f.view.initial
  const release = f.holdNext()
  rows[0] = { id: 'a', version: '2', title: '新' }
  const pending = f.view.updatedLocally('a', { title: '新', version: '2' })
  await flush()
  realtime.setReady(false)
  release()
  await pending
  assert.equal(f.signals[1].aborted, true)
  assert.equal(f.signals[2].aborted, false)
  rows[0] = { id: 'a', version: '3', title: '冲突后的值' }
  await f.view.updatedLocally('a')
  await f.view.updatedLocally('a', { version: '0' })
  assert.deepEqual(f.pages, [1, 1, 1, 1, 1])
  assert.deepEqual(f.bucket.items, rows)
})

test('初始化期间删除立即生效，断线不能丢掉删除事实，旧页和迟到创建均被拦截', async t => {
  const rows = [{ id: 'a', version: '1' }]
  const f = setup(t, rows)
  const release = f.holdNext()
  await flush()
  pushDeleted('a', -1n)
  assert.deepEqual(f.removed, [])
  pushDeleted('a', 2n)
  assert.deepEqual(f.removed, ['a'])
  realtime.setReady(false)
  assert.equal(f.signals[0].aborted, true)
  rows.splice(0)
  await f.view.createdLocally({ id: 'a', version: '1' })
  assert.deepEqual(f.bucket.items, [])
  release()
  await f.view.initial
  assert.deepEqual(f.pages, [1, 1])
  assert.deepEqual(f.bucket.items, [])
  assert.deepEqual(f.removed, ['a'])
})

test('工作区取消后旧初始化信号失效，推送、批删回执和本地回执均不得写回', async t => {
  const f = setup(t, [{ id: 'old', version: '1' }])
  const release = f.holdNext()
  await flush()
  f.view.beginDeletion('all')
  f.account.abort()
  assert.equal(f.signals[0].aborted, true)
  pushDeleted('old', 2n)
  await f.view.finishDeletion('all', ['old'])
  await f.view.createdLocally({ id: 'old', version: '1' })
  release()
  await f.view.initial
  assert.equal(f.view.isDeleted('old'), false)
  assert.deepEqual(f.removed, [])
  assert.deepEqual(f.bucket.items, [])
  assert.deepEqual(f.pages, [1])
})

test('同版本正版本回查在途时，零版本排序提示仍要求补读', async t => {
  const rows = [{ id: 'a', version: '1' }, { id: 'b', version: '1' }]
  const f = setup(t, rows)
  await f.view.initial
  rows[0] = { id: 'a', version: '2' }
  const release = f.holdNext()
  pushInvalidation('a', 2n)
  await flush()
  const pending = f.view.updatedLocally('a', { version: '2' })
  rows.reverse()
  pushInvalidation('a', 0n)
  release()
  await pending
  assert.deepEqual(f.pages, [1, 1, 1])
  assert.deepEqual(f.bucket.items, rows)
})

test('初始化期间的分支与更新按列表回查，取消置顶后采用服务端的新顺序和描述', async t => {
  const rows: SessionForGrouping[] = [{ id: 'a', version: '1' }]
  const f = setup(t, rows)
  const finish = f.holdNext()
  await flush()

  rows.unshift({ id: 'branch', parent_session_id: 'a', version: '2', is_pinned: true })
  pushInvalidation('branch', 1n)
  pushInvalidation('branch', 2n)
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
  pushInvalidation('branch', 3n)
  pushInvalidation('a', 2n)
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
  pushInvalidation('b', 0n)
  pushInvalidation('a', 0n)
  await flush()
  assert.deepEqual(f.pages, [1, 1])
  assert.deepEqual(f.bucket.items, rows)

  rows[0] = { ...rows[0], is_pinned: false }
  pushInvalidation('b', 0n)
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
  pushInvalidation('61', 0n)
  await flush()
  assert.deepEqual(f.bucket.items, rows)
  assert.deepEqual(f.pages, [1, 2, 3, 1, 2, 3])

  const release = f.holdNext()
  const stale = f.view.refresh()
  await flush()
  rows.splice(30, 1)
  rows.splice(29, 1)
  pushDeleted('29', 2n)
  pushDeleted('30', 2n)
  pushDeleted('30', 2n)
  release()
  await stale
  assert.deepEqual(f.removed, ['29', '30'])
  assert.deepEqual(f.bucket.items, rows)
  assert.equal(f.bucket.page, 2)
  assert.equal(f.bucket.total, 59)
  assert.deepEqual(f.pages.slice(6), [1, 1, 2])

  for (const row of rows.splice(0)) pushDeleted(row.id, 3n)
  await flush()
  await f.view.createdLocally({ id: '61', version: '1' })
  pushInvalidation('61', 1n)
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
  pushInvalidation('30', 2n)
  await flush()
  assert.equal(f.signals[1].aborted, true)
  assert.deepEqual(f.bucket.items, rows)

  release()
  await old
  assert.deepEqual(f.bucket.items, rows)
  assert.deepEqual(f.pages, [1, 2, 1, 2])
})

test('网页唤醒避开刚完成的连接校准和在途续页，空闲时按已加载范围补查', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const window = new EventTarget()
  Object.assign(globalThis, { window, document: new EventTarget() })
  const rows = Array.from({ length: SIDEBAR_BUCKET_PAGE_SIZE + 1 }, (_, i) => ({ id: String(i), version: '1' }))
  const f = setup(t, rows)
  t.after(() => {
    Reflect.deleteProperty(globalThis, 'window')
    Reflect.deleteProperty(globalThis, 'document')
  })
  async function wake() {
    window.dispatchEvent(new Event('online'))
    t.mock.timers.tick(500)
    await flush()
  }

  await f.view.initial
  await wake()
  assert.deepEqual(f.pages, [1])

  const release = f.holdNext()
  const more = f.view.loadMore()
  await flush()
  await wake()
  assert.equal(f.signals[1].aborted, false)
  release()
  await more
  assert.deepEqual(f.pages, [1, 2])
  assert.deepEqual(f.bucket.items, rows)

  rows.unshift({ ...rows.pop()!, version: '2' })
  await wake()
  assert.deepEqual(f.pages, [1, 2, 1, 2])
  assert.deepEqual(f.bucket.items, rows)

  f.account.abort()
  await wake()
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
  pushInvalidation('old-tenant', 1n)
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
    readFileSync(new URL('../components/sessionMutations.ts', import.meta.url), 'utf8'),
    { '@/api/chat': api, '../utils/requestContext': {} },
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
