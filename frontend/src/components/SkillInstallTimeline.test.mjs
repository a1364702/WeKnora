import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import test from 'node:test'
import ts from 'typescript'

const source = readFileSync(new URL('./SkillInstallTimeline.vue', import.meta.url), 'utf8')
const logic = source.slice(source.indexOf('const emit = defineEmits'), source.indexOf('const messages = reactive'))
const compiled = ts.transpileModule(logic, { compilerOptions: { target: ts.ScriptTarget.ES2022 } }).outputText
const deferred = () => {
  let resolve, reject
  const promise = new Promise((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
function harness(overrides = {}) {
  const watches = [], emitted = []
  let id = 0
  const state = {
    props: { configId: 'cfg', skillId: 'skill', messageId: 'run', live: true, canRetry: false },
    ref: value => ({ value }), defineEmits: () => name => emitted.push(name),
    watch: (_source, callback) => watches.push(() => callback(null, null, () => {})),
    onUnmounted() {},
    readRequestCredentials: () => ({ token: 'token', tenantId: '7' }),
    setTimeout: () => 1, clearTimeout() {}, makeSteerClientId: () => `id-${++id}`,
    i18n: { global: { t: key => key } },
    getConfigSkillGuidance: async () => ({ data: { accepting: true, messages: [] } }),
    steerConfigSkill: async () => {}, reinstallConfigSkill: async () => {},
    ...overrides,
  }
  const actions = vm.runInNewContext(`${compiled}\n({ sendGuidance, refreshGuidance, guidance, guidanceText, guidanceError, sendingGuidance })`, state)
  actions.guidance.value.accepting = true
  return { ...actions, state, watches, emitted }
}

test('uncertain sends preserve the draft and retry the same message ID', async () => {
  const calls = []
  const h = harness({ steerConfigSkill: async (...args) => {
    calls.push(args)
    if (calls.length === 1) throw new Error('network disconnected')
  } })
  h.guidanceText.value = 'Install the CLI'
  await h.sendGuidance()
  assert.equal(h.guidanceText.value, 'Install the CLI')
  assert.equal(h.guidanceError.value, 'network disconnected')
  await h.sendGuidance()
  assert.equal(calls[0][2].steer_id, calls[1][2].steer_id)
  assert.equal(calls[1][2].expected_message_id, 'run')
  assert.equal(h.guidanceText.value, '')
  assert.equal(h.guidance.value.messages.length, 1)
})

test('a success needs no extra read to acknowledge and clear the draft', async () => {
  const h = harness({ getConfigSkillGuidance: async () => { throw new Error('read failed') } })
  h.guidanceText.value = 'Verify readiness'
  await h.sendGuidance()
  assert.equal(h.guidanceText.value, '')
  assert.equal(h.guidanceError.value, '')
  assert.equal(h.guidance.value.messages[0].status, 'pending')
})

test('stale polling results cannot enable input for a different run', async () => {
  const request = deferred()
  let calls = 0
  const h = harness({ getConfigSkillGuidance: () => ++calls === 1 ? request.promise : Promise.resolve({ data: { accepting: true, messages: [] } }) })
  const poll = h.refreshGuidance(0)
  h.state.props.messageId = 'new-run'
  h.watches[0]()
  await Promise.resolve()
  request.resolve({ data: { accepting: false, messages: [] } })
  await poll
  assert.equal(h.guidance.value.accepting, true)
})

test('a run switch while sending preserves the draft instead of clearing another run', async () => {
  const request = deferred()
  const h = harness({ steerConfigSkill: () => request.promise })
  h.guidanceText.value = 'Guidance for old run'
  const sending = h.sendGuidance()
  h.state.props.messageId = 'new-run'
  h.watches[0]()
  request.resolve()
  await sending
  assert.equal(h.guidanceText.value, 'Guidance for old run')
  assert.equal(h.sendingGuidance.value, false)
})

test('verification refuses live sends and a finished run reinstalls with instructions', async () => {
  const calls = []
  const h = harness({ reinstallConfigSkill: async (...args) => calls.push(args) })
  h.guidance.value.accepting = false
  h.guidanceText.value = 'Install from the official guide'
  await h.sendGuidance()
  assert.equal(h.guidanceText.value, 'Install from the official guide')
  h.state.props.live = false
  h.state.props.canRetry = true
  await h.sendGuidance()
  assert.equal(calls.length, 1)
  assert.equal(calls[0][2], 'Install from the official guide')
  assert.deepEqual(h.emitted, ['restarted'])
})

function timeline(overrides = {}) {
  const logic = source.slice(
    source.indexOf('const messages = reactive'),
    source.indexOf('</script>'),
  )
  const js = ts.transpileModule(logic, {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText
  const identity = new AbortController()
  const requests = []
  const modelChunks = []
  const h = vm.runInNewContext(`${js}\n({ open, stop, commandOutput, loading, messages })`, {
    props: { live: true, configId: 'cfg', skillId: 'skill', sessionId: 's', messageId: 'm' },
    ref: value => ({ value }),
    reactive: value => value,
    watch() {},
    onUnmounted() {},
    getApiBaseUrl: () => '', configSkillTranscriptUrl: () => '/transcript',
    readRequestCredentials: () => ({ token: 'token', tenantId: '7', signal: identity.signal }),
    AbortController,
    i18n: { global: { locale: { value: 'en' } } },
    generateRandomString: () => 'request',
    fetchEventSource: (_url, options) => new Promise(resolve => {
      requests.push(options)
      options.signal.addEventListener('abort', resolve)
    }),
    useChatStreamHandler: () => ({
      processStreamChunk: frame => modelChunks.push(frame),
      handleMsgList() {},
    }),
    ...overrides,
  })
  return { ...h, identity, requests, modelChunks }
}

test('live output renders before tool completion and ignores a previous run', async () => {
  const h = timeline()
  const pending = h.open()
  const [handlers] = h.requests
  assert.equal(handlers.headers.Authorization, 'Bearer token')
  assert.equal(handlers.headers['X-Tenant-ID'], '7')
  await handlers.onopen({ ok: true })
  const frame = data => handlers.onmessage({ data: JSON.stringify({ response_type: 'install_output', data }) })
  const started = new Date('2026-09-10T12:00:00Z').toISOString()
  frame({ command: 'uv pip install -r requirements.lock', started_at: started, output: 'Downloading numpy', done: false })
  assert.equal(h.commandOutput.value.output, 'Downloading numpy')
  assert.equal(h.modelChunks.length, 0)
  frame({ command: 'uv pip install -r requirements.lock', started_at: started, output: 'Installed', done: true })
  assert.equal(h.commandOutput.value.done, true)

  h.identity.abort()
  assert.equal(handlers.signal.aborted, true)
  frame({ command: 'old command', output: 'late output', done: false })
  await pending
  assert.equal(h.loading.value, false)
  assert.equal(h.commandOutput.value.output, 'Installed')
})

test('切换空间时不接受迟到的引导消息，也不再轮询', async () => {
  const identity = new AbortController()
  const poll = deferred()
  let timers = 0
  const h = harness({
    readRequestCredentials: () => ({ token: 'token', tenantId: '7', signal: identity.signal }),
    getConfigSkillGuidance: () => poll.promise,
    setTimeout: () => ++timers,
  })
  h.watches[0]()
  identity.abort()
  poll.resolve({ data: { accepting: true, messages: [] } })
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(h.guidance.value.accepting, false)
  assert.equal(timers, 0)
})

test('缺少身份或等待历史记录时切换空间，不再重连时间线', async () => {
  const invalid = timeline({ readRequestCredentials: () => undefined })
  await invalid.open()
  assert.equal(invalid.requests.length, 0)

  const history = deferred()
  const started = deferred()
  const h = timeline({
    fetchEventSource: async () => {
      throw new Error('404')
    },
    getMessageList: () => {
      started.resolve()
      return history.promise
    },
    useChatStreamHandler: () => ({ handleMsgList: rows => h.messages.push(...rows) }),
  })
  const pending = h.open()
  await started.promise
  h.identity.abort()
  history.resolve({ data: [{ id: 'old' }] })
  await pending
  assert.equal(h.messages.length, 0)
  assert.equal(h.loading.value, false)
})
