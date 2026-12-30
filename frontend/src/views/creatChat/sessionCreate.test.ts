import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as pinia from 'pinia'
import * as vue from 'vue'
import { compileTemplate } from '@vue/compiler-sfc'
import { createMemoryHistory, createRouter } from 'vue-router'
import { fixture, flush } from '../../test-utils/vueFixture'
import { isRequestCanceled } from '../../utils/requestContext'
import { makeSteerClientId } from '../../utils/steerId'
import { withOptionalProjectDir } from '../../utils/hostWorkspace'

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')
const workspace = (userId = 'u', tenantId = 7) => ({ userId, tenantId, signal: new AbortController().signal })

async function setup(t: TestContext) {
  const f = fixture(t, { getItem: () => null, setItem: () => assert.fail('不持久化创建意图'), removeItem() {} }, {
    globals: { performance }, tags: { 't-button': 'button' },
  })
  const auth = vue.shallowReactive({ workspaceContext: workspace() })
  const settings = vue.reactive({ newChatRevision: 0, settings: {}, agentConfig: {}, getSuggestedQuestionsParams: () => ({}) })
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/new', component: {} }, { path: '/platform/chat/:chatid', component: {} },
  ] })
  await router.push('/new')
  const push = t.mock.method(router, 'push')
  const notify = t.mock.fn()
  const error = t.mock.fn()
  const requests: Array<{ body: any; resolve: (result: unknown) => void; reject: (error: unknown) => void }> = []
  const post = (url: string, body: any) => {
    assert.equal(url, '/api/v1/sessions')
    return new Promise((resolve, reject) => requests.push({ body, resolve, reject }))
  }
  const deps = {
    vue, pinia,
    'vue-router': { useRouter: () => router, useRoute: () => router.currentRoute.value, onBeforeRouteLeave() {} },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { error } },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/stores/settings': { useSettingsStore: () => settings },
    '@/stores/deploymentCapabilities': { useDeploymentCapabilitiesStore: () => ({}) },
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/utils/requestContext': { isRequestCanceled },
    '@/utils/steerId': { makeSteerClientId },
    '@/utils/hostWorkspace': { withOptionalProjectDir },
    '@/utils/desktopProjectDir': {}, '@/utils/questionOrigin': {}, '@/api/agent/index': {},
    '@/hooks/useKnowledgeBaseCreationNavigation': { useKnowledgeBaseCreationNavigation: () => ({}) },
    '@/api/chat/index': f.evaluate(read('../../api/chat/index.ts'), { '../../utils/request': { post } }),
    '@/components/sessionMutations': { notifySessionMutation: notify },
    '@/i18n': { __esModule: true, default: { global: { t: (key: string) => key, locale: vue.ref('zh') } } },
  }
  const menu = f.evaluate(read('../../stores/menu.ts'), deps).useMenuStore(pinia.createPinia())
  t.after(() => menu.$dispose())
  const handoff = t.mock.method(menu, 'changeFirstQuery')
  const page = f.component(new URL('./creatChat.vue', import.meta.url), {
    ...deps,
    '@/stores/menu': { useMenuStore: () => menu },
    '@/composables/useWebSessionCreate': f.evaluate(read('../../composables/useWebSessionCreate.ts'), deps),
  })
  const send = (text = '首问', name = '知识库') => page.vm.createNewSession(text, 'model', [{ type: 'kb', id: 'kb', name }])
  return { ...f, ...page, auth, settings, menu, send, router, push, notify, error, requests, handoff }
}

// 执行实际挂载、详情、上传、发送和 SSE 请求构造；只替换网络传输和无关的界面依赖。
function chatPage(f: Awaited<ReturnType<typeof setup>>, id: string, overrides = {}) {
  const source = read('../chat/index.vue')
  const part = (from: string, to: string) => source.slice(source.indexOf(from), source.indexOf(to, source.indexOf(from)))
  const calls: Array<{ url: string; body: any }> = []
  const credentials = { token: 'test', signal: f.auth.workspaceContext.signal }
  const stream = f.evaluate(read('../../api/chat/streame.ts'), {
    vue: { ...vue, onUnmounted() {} },
    '@/utils/index': { generateRandomString: () => 'request' },
    '@/utils/api-base': { getApiBaseUrl: () => '' },
    '@/utils/requestContext': { readRequestCredentials: () => credentials },
    '@/utils/chatRequestDebug': { sanitizeStreamRequestBody: () => ({}) },
    '@/utils/authRefresh': { runStreamWithAuthRetry: ({ run }: any) => run('test') },
    '@/i18n': { __esModule: true, default: { global: { t: (key: string) => key, locale: vue.ref('zh') } } },
    '@microsoft/fetch-event-source': { async fetchEventSource(url: string, options: any) {
      calls.push({ url, body: JSON.parse(options.body) })
      throw new Error('response lost')
    } },
  }).useStream()
  let before!: () => Promise<void>, mount!: () => Promise<void>
  const context = {
    ...stream, storeToRefs: pinia.storeToRefs, usemenuStore: f.menu, session_id: vue.ref(id), computed: vue.computed,
    route: { query: {} }, props: {}, onBeforeMount: (fn: typeof before) => { before = fn }, onMounted: (fn: typeof mount) => { mount = fn },
    window: { addEventListener() {} }, SESSION_MUTATION_EVENT: '', handleSessionMutation() {},
    messagesList: [] as any[], steerQueue: vue.ref([]), loading: vue.ref(false), isReplying: vue.ref(false),
    startBackgroundWork() {}, historyLoading: vue.ref(false), scrollLock: vue.ref(false),
    hasMoreHistory: vue.ref(false), historyLoadingMore: vue.ref(false), limit: vue.ref(20), getmsgList() {},
    useSettingsStoreInstance: { settings: {}, updateConversationModels() {}, hydrateSessionInputState() {} },
    currentSession: vue.ref(null), getSession: async () => ({ data: { id } }), isRequestCanceled,
    composerLocked: vue.ref(false), activitySessionId: vue.ref(''), prepareForNewOutgoingMessage() {},
    fileToBase64: async () => 'data:image/png;base64,AA==', userHasScrolledUp: vue.ref(false), scrollToBottom() {},
    t: (key: string) => key, MessagePlugin: { error: f.error }, console: { error() {} }, ...overrides,
  }
  const code = 'let chatLoadVersion = 0, pendingSuggestionAttribution = null, pendingSuggestionKnowledgeBaseIds = [];\n'
    + part('const { firstMentionedItems,', '// Capture before the initial send')
    + part('const loadSessionAndHydrate = ', 'const inputFieldRef = ref();')
    + part('const sendMsg = async', '// Quietly recover')
    + part('const sendFirstQuery = ', 'const clearData = () =>')
    + '\nreturn { firstQuery, sendFirstQuery, firstMentionedItems, firstAttachmentFiles, firstImageFiles };'
  const setup = new Function(...Object.keys(context), code)(...Object.values(context))
  const template = compileTemplate({
    filename: 'index.vue', id: 'first-query', source: part('<div v-if="firstQuery &&', '<div v-if="isAutomationSession"'),
  })
  assert.deepEqual(template.errors, [])
  const panel = f.mount({ setup: () => ({ ...context, ...setup }), render: f.evaluate(template.code, { vue }).render })
  const retry = () => panel.find(node => node.tag === 'button')?.props.onClick as (() => Promise<void>) | undefined
  return { ...context, ...setup, credentials, calls, retry, mount: async () => { await before(); await mount(); await vue.nextTick() } }
}

test('超时后同键重试；双击及等待导航时再次提交只交接一次首问', async t => {
  const f = await setup(t)
  f.vm.selectedProjectDir = ' /example '
  const first = f.send()
  await f.send()
  assert.equal(f.requests.length, 1)
  const body = f.requests[0].body
  assert.match(body.client_request_id, /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/)
  assert.equal(body.project_dir, '/example')
  assert.equal(body.kind ?? '', '')
  assert.equal(JSON.stringify(body).includes('首问'), false)
  f.requests[0].reject(new Error('timeout'))
  await first
  assert.equal(f.vm.creating, false)
  assert.equal(f.handoff.mock.callCount(), 0)
  let resume!: () => void
  f.router.beforeEach(() => new Promise<void>(resolve => { resume = resolve }))
  const retry = f.send('首问', '更新后的名称')
  assert.deepEqual(f.requests[1].body, body)
  f.requests[1].resolve({ data: { id: 's1' } })
  await flush()
  await f.send()
  resume()
  await retry
  assert.equal(f.requests.length, 2)
  assert.equal(f.notify.mock.callCount(), 1)
  assert.equal(f.push.mock.callCount(), 1)
  assert.equal(f.handoff.mock.callCount(), 1)
  assert.equal(f.menu.firstQuery, '首问')
  assert.equal(f.menu.firstQuerySessionId, 's1')
  assert.equal(f.router.currentRoute.value.params.chatid, 's1')

  for (const [id, count] of [['other', 0], ['s1', 1], ['s1', 0]] as const) {
    const chat = chatPage(f, id)
    await chat.mount()
    assert.equal(chat.calls.length, count)
    assert.equal(chat.retry(), undefined, '请求发出后结果未知也不能重试')
  }
  assert.equal(f.menu.firstQuerySessionId, '')
})

test('详情失败、附件部分上传失败均能在原会话点击重试，保留原文件且不覆盖新输入', async t => {
  const f = await setup(t)
  const image = new File(['image'], 'image.png')
  const files = ['a.txt', 'b.txt'].map(name => ({ name, file: new File(['text'], name), status: 'local' }))
  const mentions = [{ type: 'kb', id: 'kb', name: '资料' }]
  const origin = { knowledge_base_id: 'kb' }
  const create = f.vm.createNewSession('首问', 'model', mentions, [image], files, { questionOrigin: origin })
  f.requests[0].resolve({ data: { id: 's1' } })
  await create
  const failed = chatPage(f, 's1', { getSession: async () => { throw new Error('offline') } })
  await failed.mount()
  assert.ok(failed.retry())
  assert.equal(failed.calls.length, 0)
  assert.equal(failed.messagesList.length, 0)
  assert.equal(f.menu.firstQuery, '首问')
  const other = chatPage(f, 'other')
  await other.mount()
  assert.equal(other.retry(), undefined)
  const uploads: File[] = []
  const deleted: string[] = []
  const draft = vue.ref('')
  const chat = chatPage(f, 's1', {
    inputFieldRef: vue.ref({ prefill: (text: string) => { draft.value = text } }),
    uploadTemporaryAttachment: async (sid: string, file: File) => {
      assert.equal(sid, 's1')
      uploads.push(file)
      const n = uploads.length
      if (n === 2) await flush()
      if (n === 3) throw new Error('offline')
      return { data: { id: `doc-${n}`, status: 'ready' } }
    },
    deleteTemporaryAttachment: async (_sid: string, id: string) => deleted.push(id),
  })
  await chat.mount()
  assert.equal(uploads.length, 0, '重新挂载不能自动重试')
  const retry = chat.retry()!
  const attempts = Promise.all([retry(), retry()])
  draft.value = '上传期间输入的新问题'
  await attempts
  assert.equal(chat.calls.length, 0)
  assert.equal(chat.messagesList.length, 0)
  assert.equal(f.menu.firstAttachmentFiles[0].documentId, undefined)
  assert.deepEqual(deleted.sort(), ['doc-1', 'doc-2'])
  assert.equal(draft.value, '上传期间输入的新问题')
  await chat.retry()!()
  assert.deepEqual(uploads, [image, files[0].file, files[1].file, image, files[0].file, files[1].file])
  assert.equal(chat.calls.length, 1)
  assert.equal(chat.calls[0].url, '/api/v1/knowledge-chat/s1')
  const body = chat.calls[0].body
  assert.equal(body.query, '首问')
  assert.equal(body.summary_model_id, 'model')
  assert.deepEqual(body.mentioned_items, mentions)
  assert.deepEqual(body.question_origin, origin)
  assert.deepEqual(body.attachment_ids, ['doc-5', 'doc-6', 'doc-4'])
  assert.equal(chat.messagesList.length, 1)
  assert.equal(chat.retry(), undefined)
  assert.equal(f.requests.length, 1)
})

test('原会话详情重试、图片读取失败和传输前校验失败均不入列，手动重试只提交一次', async t => {
  const f = await setup(t)
  f.menu.changeFirstQuery('请看图片', [], 'model', [new File(['data'], 'image.png')], [], null, 's1')
  let details = 0, reads = 0
  const chat = chatPage(f, 's1', {
    getSession: async () => ({ data: ++details === 1 ? null : { id: 's1' } }),
    fileToBase64: async () => {
      if (++reads === 1) throw new Error('read failed')
      return 'data:image/png;base64,AA=='
    },
    uploadTemporaryAttachment: async () => ({ data: { id: 'image', status: 'ready' } }),
  })
  await chat.mount()
  assert.equal(reads, 0)
  await chat.retry()!()
  assert.equal(details, 2)
  assert.equal(reads, 1)
  chat.credentials.token = ''
  await chat.retry()!()
  assert.equal(chat.messagesList.length, 0)
  assert.equal(chat.calls.length, 0)
  chat.credentials.token = 'available'
  await chat.retry()!()
  assert.equal(chat.calls.length, 1)
  assert.deepEqual(chat.calls[0].body.attachment_ids, ['image'])
  assert.equal(f.menu.firstQuery, '')
  assert.equal(f.requests.length, 0)
})

test('首问准备期间工作区切换后，即使同 ID 也不能接管或清空新首问，嵌入页不消费', async t => {
  const f = await setup(t)
  let resolve!: (response: unknown) => void
  const held = new Promise(r => { resolve = r })
  f.menu.changeFirstQuery('原问题', [], '', [], [], null, 's1')
  const old = chatPage(f, 's1', { getSession: () => held })
  const loading = old.mount()
  await flush()
  assert.equal(f.menu.firstQueryStatus, 'sending')
  f.auth.workspaceContext = workspace('other', 8)
  assert.equal(f.menu.firstQuery, '')
  f.menu.changeFirstQuery('新问题', [], '', [], [], null, 's1')
  const embedded = chatPage(f, 's1', { props: { embeddedMode: true } })
  await embedded.mount()
  assert.equal(embedded.calls.length, 0)
  assert.equal(embedded.retry(), undefined)
  const current = chatPage(f, 's1', { getSession: () => held })
  const next = current.mount()
  await flush()
  resolve({ data: { id: 's1' } })
  await Promise.all([loading, next])
  assert.equal(old.calls.length, 0)
  assert.equal(current.calls.length, 1)
  assert.equal(current.calls[0].body.query, '新问题')
})

test('取消导航清掉首问交接，留在原页重试不另建；404、409 不自动换键重发', async t => {
  const f = await setup(t)
  f.router.beforeEach(() => false)
  const first = f.send()
  f.requests[0].resolve({ data: { id: 's1' } })
  await first
  assert.equal(f.menu.firstQuery, '')
  assert.equal(f.menu.firstQuerySessionId, '')
  for (const status of [404, 409]) {
    const retry = f.send()
    const request = f.requests.at(-1)!
    assert.equal(request.body.client_request_id, f.requests[0].body.client_request_id)
    request.reject({ status })
    await retry
    assert.equal(f.vm.creating, false)
  }
  assert.equal(f.requests.length, 3)
  assert.equal(f.push.mock.callCount(), 1)
  assert.equal(f.error.mock.callCount(), 2)
})

test('切回相同账号、租户、路由和同页明确新建均隔离迟到的回执与失败', async t => {
  const f = await setup(t)
  const tenant = f.send()
  f.auth.workspaceContext = workspace('u', 8)
  f.auth.workspaceContext = workspace()
  const account = f.send()
  f.auth.workspaceContext = workspace('other')
  f.auth.workspaceContext = workspace()
  const route = f.send()
  await f.router.replace('/new?other')
  await f.router.replace('/new')
  const draft = f.send()
  f.settings.newChatRevision++
  const current = f.send()
  assert.equal(new Set(f.requests.map(r => r.body.client_request_id)).size, 5)
  f.requests[0].resolve({ data: { id: 'tenant' } })
  f.requests[1].resolve({ data: { id: 'account' } })
  f.requests[2].reject(new Error('late'))
  f.requests[3].resolve({ data: { id: 'draft' } })
  await Promise.all([tenant, account, route, draft])
  assert.equal(f.notify.mock.callCount(), 1)
  assert.equal(f.error.mock.callCount(), 0)
  assert.equal(f.push.mock.callCount(), 0)
  assert.equal(f.vm.creating, true)
  f.requests[4].resolve({ data: { id: 'current' } })
  await current
  assert.equal(f.menu.firstQuerySessionId, 'current')
  assert.equal(f.push.mock.callCount(), 1)
})

test('改问或换目录后换键，卸载后回执不触发导航', async t => {
  const f = await setup(t)
  for (const text of ['首问', '另一个问题']) {
    const send = f.send(text)
    f.requests.at(-1)!.reject(new Error('timeout'))
    await send
  }
  f.vm.selectedProjectDir = '/other'
  const last = f.send('另一个问题')
  assert.equal(new Set(f.requests.map(r => r.body.client_request_id)).size, 3)
  f.close()
  f.requests[2].resolve({ data: { id: 'late' } })
  await last
  assert.equal(f.push.mock.callCount(), 0)
  assert.equal(f.handoff.mock.callCount(), 0)
})
