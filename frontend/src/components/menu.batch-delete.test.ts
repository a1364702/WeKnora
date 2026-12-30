import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { setImmediate as flush } from 'node:timers/promises'
import { create, toBinary } from '@bufbuild/protobuf'
import { anyPack, type Any } from '@bufbuild/protobuf/wkt'
import { CanceledError } from 'axios'
import { EventSchema } from '../gen/weknora/realtime/v1/event_pb'
import { SessionDeletedSchema, SessionInfoKeySchema } from '../gen/weknora/session/v1/session_pb'
import { InvalidationSchema } from '../gen/weknora/sync/v1/invalidation_pb'
import { realtime } from '../realtime/dispatcher'
import { fixture as vueFixture } from '../test-utils/vueFixture'
import { isRequestCanceled } from '../utils/requestContext'
import type { BatchDeleteResult } from '../api/chat'
import { computed, effectScope, ref } from 'vue'
import { ScriptTarget, transpileModule } from 'typescript'
import {
  applyBucketCountProbe, bucketHasMore, createEmptyBucket, isChannelBucketKey, mergeBucketPage,
  removeSessionsFromBuckets, SIDEBAR_BUCKET_PAGE_SIZE, type SidebarSessionBucket,
} from './sessionSidebarBuckets'
import { findSessionBucketKey } from './sessionSidebarSourceFilter'
import { useWebSessionList } from '../composables/useWebSessionList'

// Execute the sidebar handlers with deferred API responses and real bucket reconciliation.
// Mock only the dialog and API boundaries so targets and local effects remain observable.
const source = readFileSync(new URL('./menu.vue', import.meta.url), 'utf8')
const start = source.indexOf('const enterBatchMode = '),
  end = source.indexOf('const handleSessionMenuClick = ', start)
assert(start >= 0 && end > start)
interface Confirmation {
  onConfirm(): Promise<void>
  onClose?(): void
}
function fixture(t: TestContext) {
  const selected = ref(['A']),
    deleting = ref(false),
    buckets = ref<Record<string, SidebarSessionBucket>>({
      web: {
        ...createEmptyBucket({ key: 'web', apiSource: '', label: 'Chats', kind: 'web' }),
        items: [
          { id: 'A', title: 'A', created_at: '2026-11-04T00:00:00Z' },
          { id: 'B', title: 'B', created_at: '2026-11-04T00:00:00Z' },
        ],
        total: 2,
      },
    }),
    calls: string[][] = [],
    navigation: string[] = [],
    notices: string[] = [],
    updates: Record<string, unknown>[] = []
  let confirm!: Confirmation
  let settle!: (result: BatchDeleteResult) => void
  let reject!: (error: Error) => void
  let destroyed = 0
  const response = new Promise<BatchDeleteResult>((yes, no) => {
    settle = yes
    reject = no
  })
  const workspace = new AbortController()
  const scope = effectScope()
  t.after(() => {
    scope.stop()
    realtime.setReady(false)
    realtime.clearSeen()
  })
  const dismissed: string[] = []
  const remote: string[] = []
  const pages: number[] = []
  const allSessionIds = ref(['A', 'B'])
  const bucketOrder = ref(['web'])
  const channelRows: Record<string, SidebarSessionBucket['items']> = {}
  const channelPages: [string, number][] = []
  const countProbes: string[] = []
  const installWebBucket = (bucket: SidebarSessionBucket) => { buckets.value.web = bucket }
  const webSessions = scope.run(() => useWebSessionList({ userId: 'user', tenantId: 7, signal: workspace.signal }, {
    bucket: () => buckets.value.web,
    async query(page) {
      pages.push(page)
      const rows = buckets.value.web.items.map(row => ({ ...row }))
      return { rows, total: rows.length }
    },
    install: installWebBucket,
    onDeleted: (ids, local) => handlers.handleSessionDeletion(ids, local),
  }))!
  const context = {
    batchMode: ref(true),
    batchSelectedIds: selected,
    batchDeleting: deleting,
    allSessionIds,
    isAllBatchSelected: computed(() => allSessionIds.value.every(id => selected.value.includes(id))),
    batchDisplayCount: computed(() => selected.value.length),
    sessionBuckets: buckets,
    total: ref(2),
    route: { params: { chatid: 'A' } },
    router: { push: (path: string) => navigation.push(path) },
    authStore: { workspaceContext: { signal: workspace.signal } },
    isRequestCanceled,
    bucketOrder,
    bucketRequestToken: 1,
    createEmptyBucket,
    applyBucketCountProbe, bucketHasMore, mergeBucketPage, isChannelBucketKey,
    queryBucketPage: async (source: string, page: number) => {
      channelPages.push([source, page])
      const data = channelRows[source]
      const offset = (page - 1) * SIDEBAR_BUCKET_PAGE_SIZE
      return { rows: data.slice(offset, offset + SIDEBAR_BUCKET_PAGE_SIZE).map(row => ({ ...row })), total: data.length }
    },
    getSessionsList: async (_page: number, _size: number, source: string) => {
      countProbes.push(source)
      return { total: channelRows[source].length }
    },
    webSessions,
    installWebBucket,
    findSessionBucketKey,
    titleDrafts: ref({ A: 'draft A', B: 'draft B' }),
    sessionActivity: { dismiss: (id: string) => dismissed.push(id) },
    notifySessionMutation: ({ sessionId }: { sessionId: string }) => remote.push(sessionId),
    t: (key: string) => key,
    DialogPlugin: {
      confirm: (options: Confirmation) => {
        confirm = options
        return {
          destroy: () => destroyed++,
          update: (options: Record<string, unknown>) => updates.push(options),
        }
      },
    },
    MessagePlugin: {
      info: () => notices.push('info'),
      success: () => notices.push('success'),
      error: () => notices.push('error'),
    },
    batchDelSessions: (ids: string[]) => {
      calls.push(ids)
      return response
    },
    deleteAllSessions: () => {
      calls.push(['ALL'])
      return response
    },
    removeSessionsFromBuckets,
    syncMenuStoreFromBuckets() {},
  }
  const code = transpileModule(
    source.slice(start, end) +
      source.slice(source.indexOf('const probeChannelBucketCounts = '), source.indexOf('const queryBucketPage = ')) +
      source.slice(source.indexOf('const loadBucketPage = '), source.indexOf('const switchSessionBucket = ')) +
      source.slice(source.indexOf('const handleSessionDeletion = '), source.indexOf('const rebuildBucketDefinitions = ')) +
      source.slice(source.indexOf('const handleSessionMutation = '), source.indexOf('const refreshChannelSession = ')) +
      '\nreturn {handleInlineBatchDelete, toggleBatchSelect, toggleBatchSelectAll, enterBatchMode, exitBatchMode, handleSessionDeletion, handleSessionMutation, loadBucketPage};',
    { compilerOptions: { target: ScriptTarget.ES2022 } },
  ).outputText
  const handlers = new Function(...Object.keys(context), code)(...Object.values(context)) as {
    handleInlineBatchDelete(): void
    toggleBatchSelect(id: string): void
    toggleBatchSelectAll(checked: boolean): void
    enterBatchMode(): void
    exitBatchMode(): void
    handleSessionDeletion(ids: ReadonlySet<string>, local: boolean): void
    handleSessionMutation(event: { detail: object }): void
    loadBucketPage(key: string): Promise<void>
  }
  return {
    handlers,
    webSessions,
    dismissed,
    remote,
    pages,
    allSessionIds,
    bucketOrder,
    channelRows,
    channelPages,
    countProbes,
    drafts: context.titleDrafts,
    workspace,
    batchMode: context.batchMode,
    route: context.route,
    selected,
    deleting,
    buckets,
    remaining: () => buckets.value.web.items.map((row) => row.id),
    calls,
    navigation,
    notices,
    updates,
    settle,
    reject,
    confirm: () => confirm,
    destroyed: () => destroyed,
  }
}

function pushEvent(eventId: string, payload: Any) {
  realtime.dispatch(toBinary(EventSchema, create(EventSchema, { eventId, payload })))
}

function pushDeleted(eventId: string, sessionId = 'A') {
  pushEvent(eventId, anyPack(SessionDeletedSchema, create(SessionDeletedSchema, {
    key: { sessionId },
    version: 2n,
  })))
}

function bindSingleDelete(t: TestContext, f: ReturnType<typeof fixture>, delSession: () => Promise<unknown>) {
  const ui = vueFixture(t)
  const mutations = ui.evaluate(readFileSync(new URL('./sessionMutations.ts', import.meta.url), 'utf8'), {
    '../utils/requestContext': { requestIdentity: () => f.workspace },
    '@/api/chat': { delSession },
  })
  ui.window.addEventListener(mutations.SESSION_MUTATION_EVENT, event => f.handlers.handleSessionMutation(event as CustomEvent))
  return mutations.removeSession
}

test('初始化未完成即断线，已经收到的删除仍立即提示当前页且不导航', async t => {
  const f = fixture(t)
  realtime.setReady(true)
  pushDeleted('during-init')
  realtime.setReady(false)
  assert.deepEqual(f.remote, ['A'])
  assert.deepEqual(f.navigation, [])
  await f.webSessions.createdLocally({ id: 'A', version: '1' })
  await flush()
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.dismissed, ['A'])
})

test('单删在途切换工作区，旧成功回执不能写回或导航', async t => {
  const f = fixture(t)
  const remove = bindSingleDelete(t, f, async () => ({ success: true }))
  const result = remove('A')
  f.workspace.abort()
  await assert.rejects(result, { name: 'AbortError' })
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.dismissed, [])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.remote, [])
})

test('单删回声先到：只清目标草稿和选中状态，只导航和校准一次', async t => {
  const f = fixture(t)
  const remove = bindSingleDelete(t, f, async () => {
    pushDeleted('early')
    await flush()
    assert.deepEqual(f.remote, [])
    assert.deepEqual(f.navigation, [])
    return { success: true }
  })
  realtime.setReady(true)
  await flush()
  const before = f.pages.length
  assert.equal(await remove('A'), true)
  pushDeleted('late')
  f.handlers.handleSessionMutation({ detail: { sessionId: 'A', removed: true } })
  await flush()
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.drafts.value, { B: 'draft B' })
  assert.deepEqual(f.selected.value, [])
  assert.deepEqual(f.dismissed, ['A'])
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  assert.deepEqual(f.remote, [])
  assert.equal(f.pages.length, before + 1)
})

test('单删 HTTP 失败且已收到删除回声，只保留远端提示，不报本机成功或失败', async t => {
  const f = fixture(t)
  const remove = bindSingleDelete(t, f, async () => {
    pushDeleted('early')
    throw new Error('response lost')
  })
  realtime.setReady(true)
  await flush()
  assert.equal(await remove('A'), false)
  pushDeleted('duplicate')
  await flush()
  assert.deepEqual(f.remote, ['A'])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.remaining(), ['B'])
  await assert.rejects(remove('B'), /response lost/)
})

test('批删回声先到而 HTTP 失败，已确认删除按远端处理一次，不跳转', async t => {
  const f = fixture(t)
  realtime.setReady(true)
  await flush()
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  pushDeleted('early')
  assert.deepEqual(f.remote, [])
  f.settle({ success: false })
  await pending
  pushDeleted('again')
  await flush()
  assert.deepEqual(f.remote, ['A'])
  assert.deepEqual(f.notices, [])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.dismissed, ['A'])
  assert.deepEqual(f.drafts.value, { B: 'draft B' })
})

test('全删回执包含未加载的会话，保留请求期间新建的会话及其路由', async t => {
  const f = fixture(t)
  await f.webSessions.initial
  f.buckets.value.web.total = 61
  f.selected.value = ['A', 'B']
  f.route.params.chatid = 'outside'
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.route.params.chatid = 'new'
  await f.webSessions.createdLocally({ id: 'new', version: '1' })
  f.settle({ success: true, deleted_ids: ['A', 'B', 'outside'] })
  await pending
  await flush()
  assert.equal(f.buckets.value.web.total, 1)
  for (const id of ['A', 'B', 'outside']) await f.webSessions.createdLocally({ id, version: '1' })
  assert.deepEqual(f.remaining(), ['new'])
  assert.deepEqual(f.drafts.value, {})
  assert.deepEqual(f.dismissed, ['A', 'B', 'outside'])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.notices, ['success'])
  assert.deepEqual(f.pages, [1, 1, 1])
})

test('指定批删部分命中只处理实际提交的 ID，未命中的当前会话仍可更新', async t => {
  const f = fixture(t)
  await f.webSessions.initial
  f.allSessionIds.value.push('C')
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true, deleted_ids: ['B'] })
  await pending
  await flush()
  assert.deepEqual(f.calls, [['A', 'B']])
  assert.deepEqual(f.remaining(), ['A'])
  assert.deepEqual(f.dismissed, ['B'])
  assert.deepEqual(f.selected.value, ['A'])
  assert.deepEqual(f.drafts.value, { A: 'draft A' })
  assert.deepEqual(f.navigation, [])
  await f.webSessions.updatedLocally('A', { title: '仍可改名', version: '3' })
  assert.equal(f.buckets.value.web.items[0].title, '仍可改名')
})

test('全删未命中的路由、草稿、自动化和其他用户渠道均保留，晚到推送不再校准', async t => {
  const f = fixture(t)
  realtime.setReady(true)
  await flush()
  f.buckets.value.api = {
    ...createEmptyBucket({ key: 'api', apiSource: 'api', kind: 'api', label: 'API' }),
    items: [{ id: 'other', user_id: 'someone' }], loaded: true, total: 1,
  }
  f.bucketOrder.value.push('api')
  f.channelRows.api = [{ id: 'other', user_id: 'someone' }]
  f.selected.value = ['A', 'B', 'other']
  f.route.params.chatid = 'automation'
  const before = f.pages.length
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true, deleted_ids: ['A', 'unloaded'] })
  await pending
  await flush()
  pushDeleted('late')
  await flush()
  pushDeleted('late-outside', 'unloaded')
  await flush()
  assert.deepEqual(f.dismissed, ['A', 'unloaded'])
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.drafts.value, { B: 'draft B' })
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['other'])
  assert.equal(f.webSessions.isDeleted('automation'), false)
  assert.deepEqual(f.navigation, [])
  assert.equal(f.pages.length, before + 1)
})

test('全删跨帧回声含未知页时合并一次校准，回执外的删除只按远端处理', async t => {
  const f = fixture(t)
  realtime.setReady(true)
  await flush()
  const before = f.pages.length
  f.selected.value = ['A', 'B']
  f.route.params.chatid = 'independent'
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  for (const id of ['unloaded', 'A', 'independent']) {
    pushDeleted(id, id)
    await flush()
    assert.equal(f.pages.length, before)
  }
  f.settle({ success: true, deleted_ids: ['A', 'unloaded'] })
  await pending
  await flush()
  assert.equal(f.pages.length, before + 1)
  assert.deepEqual(f.remote, ['independent'])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.remaining(), ['B'])
})

for (const mode of ['单删', '指定批删', '全删']) {
  test(`${mode}只重读命中渠道一次，原第 31 行补入首页`, async t => {
    const f = fixture(t)
    await f.webSessions.initial
    const im = mode === '单删'
    const key = im ? 'im:feishu' : 'api'
    const source = im ? 'feishu' : 'api'
    const rows = Array.from({ length: 31 }, (_, i) => ({ id: `row-${i + 1}` }))
    f.channelRows[source] = rows
    f.channelRows['embed:other'] = [{ id: 'other' }]
    f.bucketOrder.value.push(key, 'embed:other')
    f.buckets.value[key] = createEmptyBucket({ key, apiSource: source, kind: im ? 'im' : 'api', label: source })
    f.buckets.value['embed:other'] = createEmptyBucket({ key: 'embed:other', apiSource: 'embed:other', kind: 'embed', label: 'other' })
    await f.handlers.loadBucketPage(key)
    await f.handlers.loadBucketPage('embed:other')
    assert.equal(f.buckets.value[key].items.length, 30)
    f.channelPages.length = 0

    if (mode === '单删') {
      const remove = bindSingleDelete(t, f, async () => {
        rows.shift()
        return { success: true }
      })
      await remove('row-1')
    } else {
      f.allSessionIds.value.push(...rows.slice(0, 30).map(row => row.id), 'other')
      f.selected.value = mode === '全删' ? [...f.allSessionIds.value] : ['row-1', 'other']
      f.handlers.handleInlineBatchDelete()
      const pending = f.confirm().onConfirm()
      rows.shift()
      f.settle({ success: true, deleted_ids: ['row-1'] })
      await pending
    }
    await flush()
    const bucket = f.buckets.value[key]
    assert.deepEqual(bucket.items.map(row => row.id), rows.map(row => row.id))
    assert.equal(bucket.page, 1)
    assert.equal(bucket.total, 30)
    assert.equal(bucketHasMore(bucket), false)
    assert.deepEqual(f.channelPages, [[source, 1]])
    assert.deepEqual(f.countProbes, mode === '全删' ? ['embed:other'] : [])
    assert.deepEqual(f.pages, mode === '单删' ? [1] : [1, 1])
  })
}

test('渠道跨页删除作废在途续页，校准到已加载末页后再继续加载', async t => {
  const f = fixture(t)
  await f.webSessions.initial
  const rows = Array.from({ length: 63 }, (_, i) => ({ id: `row-${i + 1}` }))
  f.channelRows.api = rows
  f.bucketOrder.value.push('api')
  f.buckets.value.api = createEmptyBucket({ key: 'api', apiSource: 'api', kind: 'api', label: 'API' })
  await f.handlers.loadBucketPage('api')
  await f.handlers.loadBucketPage('api')
  f.channelPages.length = 0

  const stale = f.handlers.loadBucketPage('api')
  const deleted = new Set(['row-1', 'row-31'])
  f.channelRows.api = rows.filter(row => !deleted.has(row.id))
  f.handlers.handleSessionDeletion(deleted, true)
  await f.handlers.loadBucketPage('api')
  await stale
  await flush()
  assert.deepEqual(f.channelPages, [['api', 3], ['api', 1], ['api', 2]])
  assert.equal(f.buckets.value.api.page, 2)
  assert.equal(f.buckets.value.api.total, 61)
  await f.handlers.loadBucketPage('api')
  assert.deepEqual(f.buckets.value.api.items, f.channelRows.api)
})

test('旧服务没有明细时重读网页和已加载渠道，不推断当前会话已删除', async t => {
  const f = fixture(t)
  await f.webSessions.initial
  f.buckets.value.api = {
    ...createEmptyBucket({ key: 'api', apiSource: 'api', kind: 'api', label: 'API' }),
    items: [{ id: 'survivor' }, { id: 'obsolete' }], loaded: true, page: 1, total: 2,
  }
  f.bucketOrder.value.push('api')
  f.channelRows.api = [{ id: 'survivor' }]
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true })
  await pending
  await flush()
  assert.deepEqual(f.pages, [1, 1])
  assert.deepEqual(f.channelPages, [['api', 1]])
  assert.deepEqual(f.buckets.value.api.items.map(row => row.id), ['survivor'])
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.dismissed, [])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.notices, [])
})

test('空删除明细表示实际未命中，不清草稿、不跳转、不提示删除成功', async t => {
  const f = fixture(t)
  await f.webSessions.initial
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true, deleted_ids: [] })
  await pending
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.drafts.value, { A: 'draft A', B: 'draft B' })
  assert.deepEqual(f.dismissed, [])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.notices, ['info'])
})

test('侧栏本机改名与推送合并，置顶和冲突仍各自回查', async t => {
  const f = fixture(t)
  realtime.setReady(true)
  await flush()
  const before = f.pages.length
  f.handlers.handleSessionMutation({ detail: { sessionId: 'A', patch: { title: 'new', version: '2' } } })
  pushEvent('renamed', anyPack(InvalidationSchema, create(InvalidationSchema, {
    target: anyPack(SessionInfoKeySchema, create(SessionInfoKeySchema, { sessionId: 'A' })),
    version: 2n,
  })))
  await flush()
  f.handlers.handleSessionMutation({ detail: { sessionId: 'A', patch: { title: 'old', version: '1' } } })
  await flush()
  assert.equal(f.buckets.value.web.items[0].title, 'new')
  assert.equal(f.pages.length, before + 1)
  f.handlers.handleSessionMutation({ detail: { sessionId: 'A', patch: { is_pinned: true } } })
  await flush()
  f.handlers.handleSessionMutation({ detail: { sessionId: 'A' } })
  await flush()
  assert.equal(f.pages.length, before + 3)
})

test('切换空间后，旧确认框不能提交全部删除', async t => {
  const f = fixture(t)
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  f.workspace.abort()
  await f.confirm().onConfirm()
  assert.deepEqual(f.calls, [])
  assert.deepEqual(f.notices, [])
  assert.equal(f.destroyed(), 1)
})

test('批量删除被取消时关闭确认框，不提示、不跳转', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.reject(new CanceledError())
  await pending
  assert.deepEqual(f.notices, [])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.equal(f.deleting.value, false)
  assert.equal(f.destroyed(), 1)
})

test('batch deletion freezes confirmed IDs and reconciles only those conversations', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['A']])
  // A late selection update must never change the acknowledged target set.
  f.selected.value = ['B']
  f.settle({ success: true, deleted_ids: ['A'] })
  await pending
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  assert.deepEqual(f.notices, ['success'])
})

test('batch confirmation suppresses duplicate writes and locks selection while pending', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  const first = f.confirm().onConfirm()
  const repeated = f.confirm().onConfirm()
  f.handlers.toggleBatchSelect('B')
  f.handlers.toggleBatchSelectAll(false)
  f.handlers.exitBatchMode()
  f.handlers.enterBatchMode()
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.batchMode.value, true)
  const snapshot = [...f.selected.value]
  f.settle({ success: true, deleted_ids: ['A'] })
  await Promise.all([first, repeated])
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(snapshot, ['A'])
  assert.equal(f.deleting.value, false)
  assert.equal(f.destroyed(), 1)
  assert.equal(f.updates[0]?.confirmLoading, true)
})

test('batch failures release the guard without claiming success or discarding local targets', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.reject(new Error('Synthetic interrupted response'))
  await pending
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
  assert.equal(f.destroyed(), 1)
})

test('cancelling a batch confirmation never sends a mutation', t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  f.confirm().onClose?.()
  assert.deepEqual(f.calls, [])
  assert.deepEqual(f.remaining(), ['A', 'B'])
})

test('the all-conversations action remains fixed while transport is pending', async t => {
  const f = fixture(t)
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.confirm().onClose?.()
  assert.equal(f.destroyed(), 0, 'A pending mutation cannot be dismissed as cancelled')
  f.selected.value = ['B']
  f.settle({ success: true, deleted_ids: ['A', 'B'] })
  await pending
  await f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['ALL']])
  assert.deepEqual(f.navigation, ['/platform/creatChat'])
  assert.deepEqual(f.remaining(), [])
  assert.equal(f.batchMode.value, false)
  assert.equal(f.destroyed(), 1)
})

test('the request uses the IDs acknowledged when the confirmation opened', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  f.selected.value = ['B']
  const pending = f.confirm().onConfirm()
  f.settle({ success: true, deleted_ids: ['A'] })
  await pending
  assert.deepEqual(f.calls, [['A']])
  assert.deepEqual(f.remaining(), ['B'])
})

test('an unsuccessful response preserves targets and allows a new explicit attempt', async t => {
  const f = fixture(t)
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: false })
  await pending
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.selected.value, ['A'])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
  f.handlers.handleInlineBatchDelete()
  await f.confirm().onConfirm()
  assert.deepEqual(f.calls, [['A'], ['A']])
})

test('deleting another conversation preserves the active route', async t => {
  const f = fixture(t)
  f.route.params.chatid = 'B'
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.settle({ success: true, deleted_ids: ['A'] })
  await pending
  assert.deepEqual(f.remaining(), ['B'])
  assert.deepEqual(f.navigation, [])
})

test('an empty selection never opens a confirmation or sends a request', t => {
  const f = fixture(t)
  f.selected.value = []
  f.handlers.handleInlineBatchDelete()
  assert.equal(f.confirm(), undefined)
  assert.deepEqual(f.calls, [])
})

test('a failed delete-all request preserves conversations and releases the lock', async t => {
  const f = fixture(t)
  f.selected.value = ['A', 'B']
  f.handlers.handleInlineBatchDelete()
  const pending = f.confirm().onConfirm()
  f.reject(new Error('Synthetic delete-all failure'))
  await pending
  assert.deepEqual(f.calls, [['ALL']])
  assert.deepEqual(f.remaining(), ['A', 'B'])
  assert.deepEqual(f.selected.value, ['A', 'B'])
  assert.deepEqual(f.navigation, [])
  assert.deepEqual(f.notices, ['error'])
  assert.equal(f.deleting.value, false)
})
