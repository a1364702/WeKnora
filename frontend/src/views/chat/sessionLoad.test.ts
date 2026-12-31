import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { CanceledError } from 'axios'
import { computed, effectScope, reactive, ref, shallowReactive, watch } from 'vue'
import { useRemoteSessionStream } from '../../composables/useRemoteSessionStream'
import { resolveSessionOrigin } from '../../components/sessionGrouping'
import { realtime } from '../../realtime/dispatcher'
import { createSessionActivityState, type SessionActivity } from '../../stores/sessionActivityState'
import { resourceVersion } from '../../realtime/version'
import { isRequestCanceled } from '../../utils/requestContext'
import { historyHasMoreAfterAttempt } from '../../utils/historyPagination'

// Exercise the page's actual load and route handlers with deferred transports.
const source = readFileSync(new URL('./index.vue', import.meta.url), 'utf8')
  .replaceAll('\r\n', '\n')

function block(from: string, to: string) {
  const start = source.indexOf(from)
  const end = source.indexOf(to, start)
  assert(start >= 0 && end > start, `Missing load boundary: ${from}`)
  return source.slice(start, end)
}
function deferred<T = any>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((yes, no) => {
    resolve = yes
    reject = no
  })
  return { promise, resolve, reject }
}
const flush = () => new Promise<void>((resolve) => setImmediate(resolve))
function fixture(
  options: {
    session?: (id: string) => Promise<any>
    messages?: (query: any, signal?: AbortSignal) => Promise<any>
    queue?: (id: string) => Promise<any>
    embedded?: boolean
    stream?: () => Promise<void>
    upload?: () => Promise<any>
  } = {},
) {
  let change!: (value: { chatid: string }[]) => Promise<void>
  let dispose!: () => void
  let leave!: (...args: any[]) => void
  let update!: (...args: any[]) => void
  const rows: any[] = [],
    hydrated: any[] = [],
    calls: any[] = [],
    streams: any[] = [],
    errors: any[] = [],
    sent: any[] = []
  const entries = reactive<Record<string, SessionActivity>>({})
  const context: Record<string, any> = {
    ref,
    computed,
    authStore: shallowReactive({ workspaceContext: {} }),
    historyHasMoreAfterAttempt,
    resourceVersion,
    isRequestCanceled,
    session_id: ref('A'),
    route: {},
    props: { embeddedMode: options.embedded ?? false },
    firstQuery: ref(''),
    messagesList: rows,
    steerQueue: ref([]),
    getSession:
      options.session ?? (async (id: string) => ({ data: { id, last_request_state: id } })),
    fetchMessageList: async (query: any, signal?: AbortSignal) => {
      calls.push({ ...query })
      return options.messages ? options.messages(query, signal) : { data: [] }
    },
    listSteerSession: options.queue ?? (async () => ({ items: [] })),
    useSettingsStoreInstance: {
      hydrateSessionInputState: (...args: any[]) => hydrated.push(args),
      restoreDefaultsIfSnapshotted() {},
    },
    cancelSuggestedQuestionsFetch() {},
    fetchSuggestedQuestionsIfNeeded() {},
    clearCitationChunkCache() {},
    console: { error: (...args: any[]) => errors.push(args), warn() {}, log() {} },
    watch: (source: any, callback: typeof change, options: any) => {
      if (Array.isArray(source)) change = callback
      else watch(source, callback, options)
    },
    onUnmounted: (callback: () => void) => {
      dispose = callback
    },
    onBeforeRouteLeave: (callback: typeof leave) => {
      leave = callback
    },
    onBeforeRouteUpdate: (callback: typeof update) => {
      update = callback
    },
    sessionActivity: { entries, ...createSessionActivityState(entries, async () => []) },
    isStreaming: ref(false),
    useRemoteSessionStream,
    resolveSessionOrigin,
    isAwaitingInput: (row: any) => row.run_state === 'awaiting_input',
    scrollFollow: { preserveReadingPosition() {} },
    replaceMessageRows: (batch: any[]) => rows.splice(0, rows.length, ...batch),
    notifySessionMutation: (detail: any) => calls.push(detail),
    mergeRemoteTurn: (batch: any[]) => rows.push(...batch),
    activitySessionId: ref('A'),
    stopStream() {},
    referencesDrawer: { close() {} },
    attachmentDrawer: { close() {} },
    sandboxPanel: { close() {} },
    childTabs: { reset() {} },
    backgroundItems: ref([]),
    workOutputVisible: ref(false),
    fullContent: ref(''),
    recoverPollTimer: null,
    isImRecovering: ref(false),
    window: { removeEventListener() {} },
    SESSION_MUTATION_EVENT: 'mutation',
    backgroundPoller: { dispose() {}, stop: () => calls.push('stop') },
    MessagePlugin: { info: (message: string) => calls.push(message) },
    t: (key: string) => key,
    clearComposerApproval() {},
    loadFollowUpSuggestions() {},
    findLastMessage: (predicate: (row: any) => boolean) => [...rows].reverse().find(predicate),
    persistedAssistantId: (row: any) => row.id,
    previewSteerMessage: (_rows: any[], item: any) => rows.push({ id: item.steer_id }),
    startStream: async (request: any) => {
      streams.push(request)
      await options.stream?.()
    },
    error: ref(null),
    isAttachingImStream: ref(false),
    composerLocked: ref(false),
    prepareForNewOutgoingMessage() {},
    fileToBase64: async () => 'data:image/png;base64,AA==',
    uploadTemporaryAttachment: options.upload,
    recordSend: (value: string) => sent.push(value),
  }
  for (const name of [
    'isFirstEnter',
    'scrollLock',
    'historyLoading',
    'historyLoadingMore',
    'hasMoreHistory',
    'loading',
    'isReplying',
    'userHasScrolledUp',
  ])
    context[name] = ref(name === 'hasMoreHistory')
  context.created_at = ref('')
  context.currentAssistantMessageId = ref('')
  context.limit = ref(20)
  let afterHistory!: (activeId?: string, older?: boolean) => Promise<void>
  context.handleMsgList = async (batch: any[], older: boolean, _height: number, activeId?: string) => {
    rows.push(...batch)
    await afterHistory(activeId, older)
  }
  const after = block('    onAfterMsgList: async (', '    onAgentQuery: ')
    .replace('    onAfterMsgList: ', 'const afterHistory = ')
    .replace(/,\s*$/, ';\n')
  const code =
    block('const currentSession = ref(null);', 'const isAutomationSession = ') +
    block('const loadSessionAndHydrate = ', 'const inputFieldRef = ref();') +
    block('const hydrateSteerQueue = ', 'const {\n    findLastMessage,') +
    block('watch(() => authStore.workspaceContext', 'const scrollFollow = ') +
    block('const getmsgList = ', '// 发送消息') +
    block('async function resumeAssistant(', 'const showGlobalTypingIndicator = ') +
    block('function loadHistorySuggestions()', 'let recoverSession;') +
    'function observeRemote() {\n' +
    block('let recoverSession;', 'async function resumeAssistant(') +
    'return recoverSession; }\n' +
    after +
    block('const handleSessionMutation = ', 'onBeforeMount(') +
    block('const sendMsg = ', '    // 将@提及的知识库和文件信息存入用户消息') +
    'recordSend(value); };\n' +
    block('const clearData = ', '</script>') +
    '\nreturn { currentSession, loadSessionAndHydrate, getmsgList, afterHistory, hydrateSteerQueue, handleSessionMutation, sendMsg, clearData, observeRemote };'
  const page = new Function(...Object.keys(context), code)(...Object.values(context))
  afterHistory = page.afterHistory
  return {
    page,
    observe(t: TestContext) {
      const scope = effectScope()
      const recover = scope.run(page.observeRemote)
      t.after(() => scope.stop())
      return recover as (failedId?: string) => void
    },
    context,
    rows,
    hydrated,
    calls,
    streams,
    errors,
    sent,
    change: (id: string) => change([{ chatid: id }]),
    dispose: () => dispose(),
    leave: () => leave({}, {}, () => {}),
    update: () => update({}, {}, () => {}),
  }
}

test('首屏只接入本次查询确认的助手，向上翻页和失效占位均不接流', async () => {
  for (const activeId of ['live', '']) {
    const f = fixture({ messages: async () => ({ active_assistant_message_id: activeId, data: [
      { id: 'live', role: 'assistant', is_completed: false, created_at: 'recent' },
      { id: 'stale', role: 'assistant', is_completed: false },
    ] }) })
    f.page.currentSession.value = { id: 'A' }
    await f.page.getmsgList({ session_id: 'A' })
    assert.deepEqual(f.streams.map(stream => stream.query), activeId ? ['live'] : [])
    f.context.hasMoreHistory.value = true
    f.context.isReplying.value = false
    f.context.created_at.value = 'newer'
    await f.page.getmsgList({ session_id: 'A' }, true)
    assert.equal(f.streams.length, activeId ? 1 : 0)
  }
})

test('上次离开时的标记已经过期，改为接入已确认的新轮次', async t => {
  const f = fixture({ messages: async () => ({ active_assistant_message_id: 'new', data: [
    { id: 'old', role: 'assistant', is_completed: false },
    { id: 'new', role: 'assistant', is_completed: false },
  ] }) })
  f.page.currentSession.value = { id: 'A' }
  f.context.sessionActivity.update('A', true, 'old', true)
  f.observe(t)
  await flush()
  assert.deepEqual(f.streams.map(stream => stream.query), ['new'])
})

test('恢复期间本机发问或切换空间，旧响应不能覆盖新消息', async t => {
  for (const change of ['send', 'switch']) {
    const held = deferred()
    const f = fixture({ messages: () => held.promise })
    f.page.currentSession.value = { id: 'A' }
    f.observe(t)()
    await flush()
    if (change === 'send') f.context.isReplying.value = true
    else f.context.authStore.workspaceContext = {}
    f.rows.push({ id: 'local' })
    held.resolve({ active_assistant_message_id: 'old', data: [{ id: 'old', role: 'assistant' }] })
    await flush()
    assert.deepEqual(f.rows, [{ id: 'local' }])
    assert.deepEqual(f.streams, [])
  }
})

test('漏掉多轮通知后重连，替换历史并只接续服务端确认的回答', async t => {
  const f = fixture({ messages: async () => ({ active_assistant_message_id: 'live', data: [
    { id: 'question', role: 'user', created_at: 'now' },
    { id: 'done', role: 'assistant', content: '完整回答', is_completed: true },
    { id: 'live', role: 'assistant', is_completed: false },
    { id: 'orphan', role: 'assistant', is_completed: false },
  ] }) })
  f.page.currentSession.value = { id: 'A' }
  f.context.firstQuery.value = '草稿'
  f.context.limit.value = 4
  f.context.hasMoreHistory.value = false
  f.rows.push({ id: 'removed' }, { id: 'done', content: '半句' })
  realtime.setReady(true)
  t.after(() => realtime.setReady(false))
  f.observe(t)
  realtime.setReady(false)
  realtime.setReady(true)
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['question', 'done', 'live', 'orphan'])
  assert.equal(f.rows[1].content, '完整回答')
  assert.equal(f.context.created_at.value, 'now')
  assert.equal(f.context.hasMoreHistory.value, true)
  assert.equal(f.context.firstQuery.value, '草稿')
  assert.deepEqual(f.hydrated, [])
  assert.deepEqual(f.streams, [{ session_id: 'A', query: 'live', method: 'GET', url: '/api/v1/sessions/continue-stream' }])
})

test('回查期间又断线，迟到结果不能盖过新连接，空历史清除旧行', async t => {
  const held = deferred()
  let first: AbortSignal | undefined
  const f = fixture({ messages: async (_, signal) => {
    if (first) return { data: [], active_assistant_message_id: '' }
    first = signal
    return held.promise
  } })
  f.rows.push({ id: 'old' })
  f.page.currentSession.value = { id: 'A' }
  f.observe(t)
  t.after(() => realtime.setReady(false))
  realtime.setReady(true)
  await flush()
  realtime.setReady(false)
  assert.equal(first?.aborted, true)
  realtime.setReady(true)
  await flush()
  held.resolve({ data: [{ id: 'stale' }] })
  await flush()
  assert.deepEqual(f.rows, [])
  assert.equal(f.context.hasMoreHistory.value, false)
})

test('恢复查询中收到新通知，废弃旧结果再核对，等待确认只恢复卡片', async t => {
  const held = deferred()
  let reads = 0
  const f = fixture({ messages: async () => ++reads === 1 ? held.promise : {
    active_assistant_message_id: '', data: [{ id: 'new', role: 'assistant', run_state: 'awaiting_input' }],
  } })
  f.page.currentSession.value = { id: 'A' }
  f.observe(t)()
  await flush()
  f.context.sessionActivity.update('A', true, 'new', true)
  await flush()
  held.resolve({ data: [{ id: 'old' }] })
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['new'])
  assert.deepEqual(f.streams, [])
  assert.equal(f.context.sessionActivity.entries.A, undefined)
})

test('正在接流时延后核对，失败的续流只补读一次，不重复发问', async t => {
  const f = fixture({ messages: async () => ({ active_assistant_message_id: 'live', data: [
    { id: 'live', role: 'assistant', is_completed: false },
  ] }) })
  f.page.currentSession.value = { id: 'A' }
  f.context.isStreaming.value = true
  f.rows.push({ id: 'live', role: 'assistant', content: '半句', is_completed: false })
  const recover = f.observe(t)
  recover('live')
  await flush()
  assert.deepEqual(f.calls, [])
  f.context.isStreaming.value = false
  await flush()
  assert.equal(f.calls.length, 1)
  assert.equal(f.rows[0].content, '半句')
  assert.deepEqual(f.streams, [])
})

test('阅读旧消息时回查到原游标，补齐中间页，翻页失败时不替换现有行', async t => {
  let fail = true
  const f = fixture({ messages: async ({ created_at }) => {
    if (created_at && fail) throw new Error('offline')
    return { data: created_at ? [{ id: 'old', created_at: '2026-12-20' }] : [
      { id: 'mid', created_at: '2026-12-21' }, { id: 'new', created_at: '2026-12-22' },
    ] }
  } })
  f.page.currentSession.value = { id: 'A' }
  f.rows.push({ id: 'old' })
  f.context.limit.value = 2
  f.context.userHasScrolledUp.value = true
  f.context.created_at.value = '2026-12-20'
  const recover = f.observe(t)
  recover()
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['old'])
  fail = false
  recover()
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['old', 'mid', 'new'])
  assert.equal(f.context.hasMoreHistory.value, false)
})

test('权限失效后隐藏旧消息并核对列表，不发删除通知', async t => {
  const f = fixture({ messages: async () => { throw { status: 403 } } })
  f.page.currentSession.value = { id: 'A' }
  f.rows.push({ id: 'private' })
  f.observe(t)()
  await flush()
  assert.deepEqual(f.rows, [])
  assert.equal(f.page.currentSession.value, null)
  assert.deepEqual(f.calls.at(-1), { sessionId: 'A' })
})

test('当前网页只跟随通知指定的回答，保留已有历史与分页位置', async t => {
  const f = fixture({ messages: async () => ({ data: [
    { id: 'old', role: 'assistant', is_completed: false },
    { id: 'user', role: 'user', request_id: 'q1', content: '新问题' },
    { id: 'answer', role: 'assistant', request_id: 'q1', is_completed: false },
    { id: 'different', role: 'assistant', request_id: 'q2', is_completed: false },
  ] }) })
  f.rows.push({ id: 'existing' })
  f.context.created_at.value = 'oldest'
  f.observe(t)

  f.context.sessionActivity.update('B', true, 'other', true)
  f.context.sessionActivity.update('A', true, 'local')
  await flush()
  assert.deepEqual(f.calls, [])

  f.context.sessionActivity.update('A', true, 'answer', true)
  f.context.sessionActivity.update('A', true, 'answer', true)
  await flush()
  assert.deepEqual(f.rows.map(row => row.id), ['existing', 'user', 'answer'])
  assert.equal(f.context.created_at.value, 'oldest')
  assert.deepEqual(f.streams, [
    { session_id: 'A', query: 'answer', method: 'GET', url: '/api/v1/sessions/continue-stream' },
  ])
})

test('远端快速完成时补齐终态，不向旧的未完成消息发起续流', async t => {
  const held = deferred()
  const reply = { id: 'answer', role: 'assistant', request_id: 'q1' }
  let reads = 0
  const f = fixture({ messages: async () => ++reads === 1 ? held.promise : {
    data: [{ ...reply, is_completed: true, content: '已完成' }],
  } })
  f.observe(t)
  f.context.sessionActivity.update('A', true, 'answer', true)
  await flush()
  f.context.sessionActivity.update('A', false, 'answer')
  held.resolve({ data: [{ ...reply, is_completed: false }] })
  await flush()

  assert.equal(f.rows[0].content, '已完成')
  assert.deepEqual(f.streams, [])
})

test('历史加载期间保留远端通知，开始和结束同轮到达也能看见回答', async t => {
  const f = fixture({ messages: async () => ({ data: [{ id: 'done', role: 'assistant', is_completed: true }] }) })
  f.context.historyLoading.value = true
  f.observe(t)
  f.context.sessionActivity.update('A', true, 'done', true)
  f.context.sessionActivity.update('A', false, 'done')
  await flush()
  assert.equal(f.calls.length, 0)

  f.context.historyLoading.value = false
  await flush()
  assert.equal(f.rows[0].id, 'done')
  assert.deepEqual(f.streams, [])
})

test('切换工作区使旧会话的远端接流请求失效', async t => {
  const held = deferred()
  const f = fixture({ messages: () => held.promise })
  f.observe(t)
  f.context.sessionActivity.update('A', true, 'answer', true)
  await flush()
  assert.equal(f.calls.length, 1)
  f.context.authStore.workspaceContext = {}
  held.resolve({ data: [{ id: 'answer', role: 'assistant', is_completed: false }] })
  await flush()
  assert.deepEqual(f.rows, [])
  assert.deepEqual(f.streams, [])
})

test('后发通知先返回时，旧轮次不能插入消息或抢占流', async t => {
  const held = deferred()
  let reads = 0
  const f = fixture({ messages: async () => ++reads === 1 ? held.promise : {
    data: [{ id: 'new', role: 'assistant', is_completed: false }],
  } })
  f.observe(t)
  f.context.sessionActivity.update('A', true, 'old', true)
  await flush()
  f.context.sessionActivity.update('A', true, 'new', true)
  await flush()
  held.resolve({ data: [{ id: 'old', role: 'assistant', is_completed: true }] })
  await flush()

  assert.deepEqual(f.rows.map(row => row.id), ['new'])
  assert.deepEqual(f.streams.map(stream => stream.query), ['new'])
})

test('等待确认的回答只补历史，嵌入页不观察网页通知', async t => {
  const f = fixture({ messages: async () => ({
    data: [{ id: 'suspended', role: 'assistant', is_completed: false, run_state: 'awaiting_input' }],
  }) })
  const embedded = fixture({ embedded: true })
  for (const page of [f, embedded]) {
    page.observe(t)
    page.context.sessionActivity.update('A', true, 'suspended', true)
  }
  await flush()

  assert.equal(f.rows[0].id, 'suspended')
  assert.deepEqual(f.streams, [])
  assert.deepEqual(embedded.calls, [])
})

test('本机正在处理历史续流时，不再为同一轮建立第二条连接', async t => {
  const f = fixture()
  f.context.isReplying.value = true
  f.context.currentAssistantMessageId.value = 'reply'
  f.rows.push({ id: 'reply', role: 'assistant', is_completed: false })
  f.observe(t)
  f.context.sessionActivity.update('A', true, 'reply', true)
  await f.page.afterHistory()
  await flush()
  assert.deepEqual(f.calls, [])
  assert.deepEqual(f.streams, [])
})

test('工作区切换时原路由不变，待发首问也不能继续发送', async () => {
  const held = deferred()
  const f = fixture({ session: () => held.promise })
  const pending = f.page.sendMsg('上一轮首问')
  f.context.authStore.workspaceContext = {}
  held.resolve({ data: { id: 'A' } })
  await pending
  assert.deepEqual(f.sent, [])
  assert.deepEqual(f.hydrated, [])
  assert.equal(f.page.currentSession.value, null)
})

test('详情和历史请求取消时不报告加载失败', async () => {
  const canceled = async () => {
    throw new CanceledError()
  }
  const f = fixture({ session: canceled, messages: canceled })
  await f.page.loadSessionAndHydrate('A')
  await f.page.getmsgList({ session_id: 'A' })
  assert.deepEqual(f.errors, [])
  assert.deepEqual(f.rows, [])
})

test('首问上传图片或文档时取消，不继续发送并释放发送状态', async () => {
  const f = fixture({
    upload: async () => {
      throw new CanceledError()
    },
  })
  for (const image of [true, false]) {
    await f.page.sendMsg('首问', '', [], image ? [{}] : [], image ? [] : [{ file: {} }])
    assert.equal(f.context.loading.value, false)
    assert.equal(f.context.isReplying.value, false)
  }
  assert.deepEqual(f.errors, [])
  assert.deepEqual(f.sent, [])
})

test('远端删除只停止当前会话，保留消息和输入草稿', async () => {
  const f = fixture()
  f.context.firstQuery.value = '未发送'
  f.rows.push({ id: 'message' })
  f.page.handleSessionMutation({ detail: { sessionId: 'B', remoteDeleted: true } })
  assert.deepEqual(f.calls, [])
  f.page.handleSessionMutation({ detail: { sessionId: 'A', remoteDeleted: true } })
  f.page.handleSessionMutation({ detail: { sessionId: 'A', remoteDeleted: true } })
  assert.deepEqual(f.calls, ['stop', 'chatHeader.deleteSuccess'])
  assert.equal(f.context.session_id.value, 'A')
  assert.equal(f.context.firstQuery.value, '未发送')
  assert.deepEqual(f.rows, [{ id: 'message' }])
})

test('两端都处理停止帧，观察端处理完再结束本地续流', () => {
  const chunk = new Function(
    'onChunk', 'processStreamChunk', 'lastStreamRequest', 'stopStream',
    block('onChunk((data) => {', 'const handleSessionMutation = '),
  )
  for (const method of ['GET', 'POST']) {
    const calls: string[] = []
    chunk(
      (receive: Function) => receive({ response_type: 'stop', id: 'request', done: true }),
      (data: { response_type: string }) => calls.push(data.response_type),
      ref({ method }),
      () => calls.push('close'),
    )
    assert.deepEqual(calls, method === 'GET' ? ['stop', 'close'] : ['stop'])
  }
})

test('迟到的单轮标题只通知列表回查，旧版本回执不覆盖手动标题', () => {
  const f = fixture()
  const events: any[] = []
  const chunk = new Function(
    'onChunk',
    'props',
    'session_id',
    'usemenuStore',
    'notifySessionMutation',
    block('onChunk((data) => {', 'const handleSessionMutation = '),
  )
  chunk(
    (receive: Function) => receive({
      response_type: 'session_title',
      content: '自动标题',
      data: { session_id: 'A' },
    }),
    f.context.props,
    f.context.session_id,
    { changeIsFirstSession() {} },
    (event: any) => events.push(event),
  )
  assert.deepEqual(events, [{ sessionId: 'A' }])

  f.page.currentSession.value = { id: 'A', version: '9007199254740993', title: '手动标题' }
  f.page.handleSessionMutation({
    detail: {
      sessionId: 'A',
      patch: { title: '旧标题', version: '9007199254740992' },
    },
  })
  assert.equal(f.page.currentSession.value.title, '手动标题')
})

test('returning to A ignores detail and composer settings from its previous visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: { id, last_request_state: id + '-current' } }
    },
  })
  const old = f.page.loadSessionAndHydrate('A')
  await f.change('B')
  await f.change('A')
  held.resolve({ data: { id: 'A', last_request_state: 'A-stale' } })
  await old
  assert.equal(f.page.currentSession.value.last_request_state, 'A-current')
  assert.equal(
    f.hydrated.some((args) => args[0] === 'A-stale'),
    false,
  )
})

test('returning to A ignores history and cursor from its previous visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    messages: async (query) => {
      if (query.session_id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: [{ id: query.session_id + '-current', created_at: 'current' }] }
    },
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await f.change('B')
  await flush()
  await f.change('A')
  await flush()
  held.resolve({ data: [{ id: 'A-stale', created_at: 'stale' }] })
  await old
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['A-current'],
  )
  assert.equal(f.context.created_at.value, 'current')
})

test('obsolete route hydration does not start another request for the current chat', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'B' && first) {
        first = false
        return held.promise
      }
      return { data: { id } }
    },
  })
  const old = f.change('B')
  await f.change('A')
  await flush()
  const before = f.calls.length
  held.resolve({ data: { id: 'B' } })
  await old
  await flush()
  assert.equal(f.calls.length, before)
})

test('an old history completion cannot release the new visit loading flags', async () => {
  const oldPage = deferred(),
    currentPage = deferred()
  const f = fixture({
    messages: async (query) => (query.session_id === 'A' ? oldPage.promise : currentPage.promise),
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await f.change('B')
  await flush()
  f.context.historyLoadingMore.value = true
  oldPage.resolve({ data: [] })
  await old
  assert.equal(f.context.historyLoading.value, true)
  assert.equal(f.context.historyLoadingMore.value, true)
  currentPage.resolve({ data: [] })
  await flush()
  assert.equal(f.context.historyLoading.value, false)
})

test('an obsolete failed page leaves the current visit and its pagination state alone', async () => {
  const held = deferred()
  const f = fixture({
    messages: async (query) => (query.session_id === 'A' ? held.promise : { data: [] }),
  })
  const old = f.page.getmsgList({ session_id: 'A' }, true)
  await f.change('B')
  await flush()
  f.context.historyLoading.value = true
  f.context.historyLoadingMore.value = true
  held.reject(new Error('Synthetic old failure'))
  await old
  assert.equal(f.context.historyLoading.value, true)
  assert.equal(f.context.historyLoadingMore.value, true)
  assert.equal(f.errors.length, 0)
})

test('leaving or disposing the page invalidates pending detail and history writes', async () => {
  for (const action of ['leave', 'dispose'] as const) {
    const detail = deferred(),
      history = deferred()
    const f = fixture({ session: () => detail.promise, messages: () => history.promise })
    const pending = [f.page.loadSessionAndHydrate('A'), f.page.getmsgList({ session_id: 'A' })]
    f[action]()
    detail.resolve({ data: { id: 'A', last_request_state: 'late' } })
    history.resolve({ data: [{ id: 'late', created_at: 'late' }] })
    await Promise.all(pending)
    assert.equal(f.page.currentSession.value, null, action)
    assert.deepEqual(f.rows, [], action)
    assert.deepEqual(f.hydrated, [], action)
  }
})

test('a stale queue restore cannot inject messages or resume a stream in another visit', async () => {
  const queue = deferred()
  const f = fixture({ queue: () => queue.promise })
  const old = f.page.getmsgList({ session_id: 'A' })
  // Trigger the real post-history callback with an incomplete assistant.
  f.rows.push({ id: 'A-assistant', role: 'assistant', is_completed: false })
  const after = f.page.afterHistory()
  await f.change('B')
  f.rows.push({ id: 'B-assistant', role: 'assistant', is_completed: false })
  queue.resolve({ items: [{ steer_id: 'old-steer', delivery: 'inject', content: 'old' }] })
  await Promise.all([old, after])
  await flush()
  assert.equal(
    f.rows.some((row) => row.id === 'old-steer'),
    false,
  )
  assert.deepEqual(f.streams, [])
  assert.deepEqual(f.context.steerQueue.value, [])
})

test('current failures preserve the history cursor and a later retry can succeed', async () => {
  let failing = true
  const f = fixture({
    messages: async () => {
      if (failing) throw new Error('Synthetic current failure')
      return { data: [{ id: 'older', created_at: 'older' }] }
    },
  })
  f.rows.push({ id: 'existing' })
  f.context.created_at.value = 'cursor'
  await f.page.getmsgList({ session_id: 'A', created_at: 'cursor' }, true)
  assert.equal(f.context.created_at.value, 'cursor')
  assert.equal(f.context.hasMoreHistory.value, true)
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['existing'],
  )
  failing = false
  await f.page.getmsgList({ session_id: 'A', created_at: 'cursor' }, true)
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['existing', 'older'],
  )
})

test('current detail retains a new-chat draft and embedded detail skips global settings', async () => {
  const f = fixture()
  f.context.firstQuery.value = 'draft'
  await f.page.loadSessionAndHydrate('A')
  assert.deepEqual(f.hydrated, [['A', true]])
  const embedded = fixture({ embedded: true })
  await embedded.page.loadSessionAndHydrate('A')
  await embedded.change('B')
  assert.deepEqual(embedded.hydrated, [])
  assert.deepEqual(embedded.calls, [])
})

test('a send waiting for old detail hydration cannot continue in the next visit', async () => {
  const held = deferred()
  let first = true
  const f = fixture({
    session: async (id) => {
      if (id === 'A' && first) {
        first = false
        return held.promise
      }
      return { data: { id } }
    },
  })
  const pending = f.page.sendMsg('A draft')
  await f.change('B')
  held.resolve({ data: { id: 'A' } })
  await pending
  assert.deepEqual(f.sent, [])
  await f.page.sendMsg('B draft')
  assert.deepEqual(f.sent, ['B draft'])
})

test('clearing messages invalidates the earlier history response', async () => {
  const held = deferred()
  const f = fixture({ messages: () => held.promise })
  f.context.historyLoading.value = true
  const old = f.page.getmsgList({ session_id: 'A' })
  f.page.handleSessionMutation({ detail: { sessionId: 'A', messagesCleared: true } })
  held.resolve({ data: [{ id: 'cleared', created_at: 'old' }] })
  await old
  assert.deepEqual(f.rows, [])
  assert.equal(f.context.historyLoading.value, false)
  assert.equal(f.context.hasMoreHistory.value, true)
})

test('late detail failures do not report errors against a later visit', async () => {
  const held = deferred()
  const f = fixture({ session: async (id) => (id === 'A' ? held.promise : { data: { id } }) })
  const old = f.page.loadSessionAndHydrate('A')
  await f.change('B')
  held.reject(new Error('Synthetic obsolete denial'))
  await old
  assert.equal(f.page.currentSession.value.id, 'B')
  assert.deepEqual(f.errors, [])
})

test('an obsolete explicit history request does not consume the current pagination lock', async () => {
  const f = fixture()
  await f.change('B')
  await flush()
  const count = f.calls.length
  await f.page.getmsgList({ session_id: 'A' }, true)
  assert.equal(f.calls.length, count)
  assert.equal(f.context.historyLoadingMore.value, false)
})

test('embedded disposal prevents its pending history from resuming a stream', async () => {
  const held = deferred()
  const f = fixture({ embedded: true, messages: () => held.promise })
  const old = f.page.getmsgList({ session_id: 'A' })
  f.dispose()
  held.resolve({
    data: [{ id: 'embedded-old', created_at: 'old', role: 'assistant', is_completed: false }],
  })
  await old
  assert.deepEqual(f.rows, [])
  assert.deepEqual(f.streams, [])
})

test('current history still restores the queue and resumes its incomplete reply', async () => {
  const f = fixture({
    messages: async () => ({
      data: [
        { id: 'reply-A', role: 'assistant', is_completed: false, channel: 'im', created_at: 'now' },
      ],
    }),
    queue: async () => ({
      items: [{ steer_id: 'queued-A', content: 'current', delivery: 'inject' }],
    }),
  })
  await f.page.getmsgList({ session_id: 'A' })
  assert.equal(f.context.steerQueue.value[0].steer_id, 'queued-A')
  assert.deepEqual(f.streams, [
    { session_id: 'A', query: 'reply-A', method: 'GET', url: '/api/v1/sessions/continue-stream' },
  ])
  assert.equal(f.context.isAttachingImStream.value, false)
})

test('old stream completion does not clear the next visit IM attach flag', async () => {
  const held = deferred()
  const f = fixture({
    stream: () => held.promise,
    messages: async (query) => ({
      data:
        query.session_id === 'A'
          ? [
              {
                id: 'reply-A',
                role: 'assistant',
                is_completed: false,
                channel: 'im',
                created_at: 'old',
              },
            ]
          : [],
    }),
  })
  const old = f.page.getmsgList({ session_id: 'A' })
  await flush()
  assert.equal(f.streams.length, 1)
  await f.change('B')
  await flush()
  f.context.isAttachingImStream.value = true
  held.resolve(undefined)
  await old
  assert.equal(f.context.isAttachingImStream.value, true)
})

test('an embedded view keeps its pending history when the host route changes', async () => {
  const held = deferred()
  const f = fixture({ embedded: true, messages: () => held.promise })
  const pending = f.page.getmsgList({ session_id: 'A' })
  f.update()
  f.leave()
  await f.change('B')
  held.resolve({ data: [{ id: 'embedded-current', created_at: 'now' }] })
  await pending
  assert.deepEqual(
    f.rows.map((row) => row.id),
    ['embedded-current'],
  )
})
