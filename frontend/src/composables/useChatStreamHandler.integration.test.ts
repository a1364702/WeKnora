import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'
import * as finalContent from '../utils/finalArtifactContent.ts'
import * as history from '../utils/rag-pipeline-history.ts'
import * as timestamps from '../utils/messageTimestamp.ts'
import * as steering from '../utils/steerStreamFork.ts'
import * as dataChange from '../utils/assistantDataChange.ts'
import * as thinkBlocks from '../utils/thinkBlocks.ts'
import * as hostApproval from '../views/chat/components/hostApproval.ts'
import { useProtectedImageRecovery } from './useProtectedImageRecovery.ts'
import { clearProtectedFileFailureCache, hydrateProtectedFileImages } from '../utils/security.ts'
import { setDefaultProtectedFileAccess } from '../utils/protectedFileAccess.ts'
import { setRequestIdentity } from '../utils/requestContext.ts'
import type { useChatStreamHandler as StreamHandler } from './useChatStreamHandler.ts'

// Load the entire production SSE handler, not a sliced switch branch. Only
// useI18n needs a setup-context stub; every state transition/helper is real.
const source = readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8')
const compiled = ts.transpileModule(source, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const modules: Record<string, unknown> = {
  vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
  '@/utils/finalArtifactContent': finalContent,
  '@/utils/rag-pipeline-history': history,
  '@/utils/messageTimestamp': timestamps,
  '@/utils/steerStreamFork': steering,
  '@/utils/assistantDataChange': dataChange,
  '@/utils/thinkBlocks': thinkBlocks,
  '@/views/chat/components/hostApproval': hostApproval,
}
const exports: { useChatStreamHandler?: typeof StreamHandler } = {}
vm.runInNewContext(compiled, {
  exports, console,
  require: (id: string) => {
    assert.ok(id in modules, `unexpected import ${id}`)
    return modules[id]
  },
})
const useChatStreamHandler = exports.useChatStreamHandler!

function setup(t: TestContext, mode: 'ordinary' | 'quick-timeline' | 'agent') {
  const effects = vue.effectScope()
  const oldWindow = (globalThis as any).window
  const oldFetch = globalThis.fetch
  const oldStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const storage = new Map([
    ['weknora_user', '{"id":"user"}'],
    ['weknora_token', 'jwt'],
  ])
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => storage.get(key) ?? null,
    },
  })
  setRequestIdentity('user', 2)
  ;(globalThis as any).window = { location: { origin: 'http://localhost' }, addEventListener() {} }
  clearProtectedFileFailureCache()
  t.after(() => {
    effects.stop()
    setRequestIdentity('', null)
    if (oldStorage) Object.defineProperty(globalThis, 'localStorage', oldStorage)
    else Reflect.deleteProperty(globalThis, 'localStorage')
    globalThis.fetch = oldFetch
    ;(globalThis as any).window = oldWindow
    setDefaultProtectedFileAccess(null)
    clearProtectedFileFailureCache()
  })
  const source = `local://2/exports/${mode}-${encodeURIComponent(t.name)}.png`
  const attrs: Record<string, string> = { src: source }
  const img = {
    dataset: {} as Record<string, string>, style: { display: '' },
    get src() { return attrs.src }, set src(value: string) { attrs.src = value },
    getAttribute: (key: string) => attrs[key] || '',
    setAttribute: (key: string, value: string) => { attrs[key] = value },
    removeAttribute: (key: string) => { delete attrs[key] },
  }
  const root = { querySelectorAll: () => [img] } as unknown as ParentNode
  const message = vue.reactive<Record<string, any>>({
    id: 'assistant', assistant_message_id: 'assistant', request_id: 'request', role: 'assistant',
    content: '', is_completed: false, isAgentMode: mode !== 'ordinary',
  })
  const messagesList = vue.reactive([message])
  const loading = vue.ref(true), isReplying = vue.ref(true)
  const currentAssistantMessageId = vue.ref('assistant'), fullContent = vue.ref('')
  const replies: string[] = [], turns: unknown[] = [], errors: string[] = []
  const onGenerationStopped = t.mock.fn()
  const handler = useChatStreamHandler({
    messagesList, loading, isReplying, currentAssistantMessageId, fullContent,
    onGenerationStopped,
    isAgentStreamSession: () => mode === 'agent', scrollToBottom() {},
    onReplyComplete: content => replies.push(content), onTurnComplete: message => turns.push(message),
    onError: error => errors.push(error),
  })
  const access = () => ({ mode: 'message' as const, sessionId: 'session', messageId: String(message.assistant_message_id) })
  const revealed = vue.ref(Number.MAX_SAFE_INTEGER)
  const ready = vue.computed(() => Boolean(message.is_completed) && !message.persistence_error
    && revealed.value >= message.content.length)
  effects.run(() => useProtectedImageRecovery(() => root, access, () => ready.value))
  let persisted = false
  const requests: Array<{ url: string; headers: unknown }> = []
  globalThis.fetch = async (url, init) => {
    requests.push({ url: String(url), headers: init?.headers })
    // Immediate body decoding makes flushing Vue/microtasks deterministic.
    return {
      ok: persisted, status: persisted ? 200 : 403,
      headers: new Headers(), blob: async () => new Blob(['png'], { type: 'image/png' }),
    } as Response
  }
  const answer = `![host image](${source})`
  const send = (response_type: string, content = '', done = false, data: Record<string, unknown> = {}) => {
    handler.processStreamChunk({ id: 'request', response_type, content, done, data })
  }
  return {
    message, messagesList, loading, isReplying, currentAssistantMessageId, replies, turns, errors, img, requests, answer, send, revealed,
    mergeRemoteTurn: handler.mergeRemoteTurn,
    replaceMessageRows: handler.replaceMessageRows,
    markInFlightAssistantStopped: handler.markInFlightAssistantStopped,
    onGenerationStopped, fullContent,
    persist: () => { persisted = true },
    render: () => hydrateProtectedFileImages(root, access()),
    flush: async () => {
      await vue.nextTick()
      await vue.nextTick()
      await new Promise(resolve => setImmediate(resolve))
    },
  }
}

test('远端补齐问题和占位后，续流从头回放只显示一次正文', async t => {
  const h = setup(t, 'agent')
  h.messagesList.splice(0)
  const question = { id: 'user', request_id: 'request', role: 'user', content: '问题', is_completed: true }
  const reply = { id: 'assistant', request_id: 'request', role: 'assistant', content: '已', is_completed: false }
  h.mergeRemoteTurn([question, reply])
  h.mergeRemoteTurn([question, reply])
  assert.deepEqual(h.messagesList.map(row => row.id), ['user', 'assistant'])

  h.send('agent_query')
  h.send('answer', '已', false, { event_id: 'answer' })
  await vue.nextTick()
  assert.equal(h.messagesList[1].agentEventStream[0].content, '已')
  h.send('answer', '收到', false, { event_id: 'answer' })
  h.send('complete')
  assert.equal(h.messagesList[1].agentEventStream[0].content, '已收到')
  assert.equal(h.messagesList[1].is_completed, true)
  assert.equal(h.messagesList.length, 2)
})

test('重连替换旧半句和已删除行，重放只写入恢复后的回答', t => {
  const h = setup(t, 'agent')
  h.send('agent_query')
  h.send('answer', '旧', false, { event_id: 'answer' })
  h.replaceMessageRows([
    { id: 'assistant', request_id: 'request', role: 'assistant', content: '新', is_completed: false },
  ])
  h.send('agent_query')
  h.send('answer', '新的回答', false, { event_id: 'answer' })
  h.send('complete')
  assert.equal(h.messagesList.length, 1)
  assert.equal(h.messagesList[0].agentEventStream[0].content, '新的回答')
  h.replaceMessageRows([])
  assert.equal(h.messagesList.length, 0)
})

test('已完成的远端快照能更新同 ID 的未完成助手，保留消息位置', t => {
  const h = setup(t, 'ordinary')
  h.mergeRemoteTurn([{ id: 'assistant', role: 'assistant', content: '最终结果', is_completed: true }])
  assert.equal(h.messagesList.length, 1)
  assert.equal(h.message.content, '最终结果')
  assert.equal(h.message.is_completed, true)
})

test('观察端回放中收到停止帧，保留已收到的回答并结束当前片段', t => {
  const h = setup(t, 'agent')
  h.messagesList.splice(0)
  h.mergeRemoteTurn([{ id: 'assistant', role: 'assistant', request_id: 'request', is_completed: false }])
  h.send('agent_query')
  h.send('answer', '已收到', false, { event_id: 'answer' })
  h.send('stop', '', true)

  const [reply] = h.messagesList
  assert.equal(reply.content, '已收到')
  assert.equal(reply.agentEventStream[0].content, '已收到')
  assert.equal(reply.agentEventStream[0].done, true)
  assert.equal(reply.agentEventStream[1].type, 'stop')
  assert.equal(reply.is_completed, true)
  assert.equal(h.isReplying.value, false)
  assert.equal(h.currentAssistantMessageId.value, '')
  assert.equal(h.onGenerationStopped.mock.callCount(), 1)
  assert.deepEqual(h.turns, [])
})

for (const remote of [false, true]) {
  test(`插入追问后${remote ? '远端' : '本地'}停止，只在最后一段标记停止`, t => {
    const h = setup(t, 'agent')
    h.send('agent_query')
    h.send('answer', '前段', false, { event_id: 'first' })
    h.send('user_message_injected', '', false, { steer_id: 'steer', content: '追问' })
    h.send('thinking', '后段', false, { event_id: 'second' })
    if (remote) h.send('stop', 'Generation stopped by user', true)
    else h.markInFlightAssistantStopped('assistant')

    const [first, , last] = h.messagesList
    assert.equal(first.content, '前段')
    assert.equal(first.agentEventStream.length, 1)
    assert.equal(last.is_completed, true)
    assert.equal(last.agentEventStream[0].content, '后段')
    assert.equal(last.agentEventStream[0].thinking, false)
    assert.equal(last.agentEventStream[1].type, 'stop')
    assert.equal(last.agentEventStream.length, 2)
  })
}

test('a continuation created during replay renders each answer chunk before completion', async t => {
  const h = setup(t, 'agent')
  h.send('agent_query')
  h.send('user_message_injected', '', false, { steer_id: 'steer', content: 'Please continue' })
  const continuation = h.messagesList[2]
  assert.equal(continuation.role, 'assistant')

  const rendered: string[] = []
  const stop = vue.watchEffect(() => {
    const text = continuation.agentEventStream[0]?.content
    if (text) rendered.push(text)
  })
  t.after(stop)

  h.send('answer', 'First', false, { event_id: 'answer' })
  await vue.nextTick()
  assert.deepEqual(rendered, ['First'])
  h.send('answer', ' chunk', false, { event_id: 'answer' })
  await vue.nextTick()
  assert.deepEqual(rendered, ['First', 'First chunk'])
  assert.equal(continuation.is_completed, false)
})

for (const mode of ['ordinary', 'quick-timeline', 'agent'] as const) {
  test(`${mode}：发起端收到远端停止，保留正文并清理输入状态，不触发正常完成回调`, t => {
    const h = setup(t, mode)
    h.send('answer', '已有正文', false, { event_id: 'answer' })
    h.send('stop', 'Generation stopped by user', true)

    assert.equal(h.message.content, '已有正文')
    assert.equal(h.message.is_completed, true)
    assert.equal(h.loading.value, false)
    assert.equal(h.isReplying.value, false)
    assert.equal(h.fullContent.value, '')
    assert.equal(h.currentAssistantMessageId.value, '')
    assert.equal(h.onGenerationStopped.mock.callCount(), 1)
    assert.deepEqual(h.replies, [])
    assert.deepEqual(h.turns, [])
  })

  test(`${mode}: answer.done → persistence → complete retries the image exactly once`, async t => {
    const h = setup(t, mode)
    h.send('answer', h.answer, false, { event_id: 'answer' })
    await h.render() // Actual streaming render before authorization evidence is saved.
    assert.equal(h.requests.length, 1)
    h.send('answer', '', true, { event_id: 'answer', done: true })
    await h.flush() // Arbitrarily slow checkpoint/artifact collection can run here.
    assert.equal(h.message.is_completed, false)
    assert.equal(h.isReplying.value, true)
    assert.equal(h.currentAssistantMessageId.value, 'assistant')
    assert.equal(h.replies.length, 0)
    assert.equal(h.turns.length, 0)
    assert.equal(h.requests.length, 1, 'answer.done must not trigger the final retry')
    h.persist()
    h.send('complete', '', true, { final_content: h.answer, artifacts: [{ file_name: 'chart.png' }] })
    await h.flush()
    assert.match(h.img.src, /^blob:/)
    assert.equal(h.requests.length, 2, 'completion bypasses the earlier 403 cooldown')
    assert.equal(h.message.content, h.answer)
    assert.equal(h.message.is_completed, true)
    assert.equal(h.isReplying.value, false)
    assert.equal(h.replies.length, 1)
    assert.equal(h.turns.length, 1)
    assert.equal(h.message.artifacts[0].file_name, 'chart.png')
  })

  test(`${mode}: persistence failure preserves the streamed answer and timeline`, async t => {
    const h = setup(t, mode)
    h.send('answer', h.answer, false, { event_id: 'answer' })
    h.send('answer', '', true, { event_id: 'answer', done: true })
    const timeline = JSON.stringify(h.message.agentEventStream)
    h.send('error', 'Failed to save assistant message', true, { stage: 'message_persistence' })
    await h.flush()
    assert.equal(h.message.content, h.answer)
    assert.equal(JSON.stringify(h.message.agentEventStream), timeline)
    assert.equal(h.message.persistence_error, 'Failed to save assistant message')
    assert.equal(h.message.is_completed, true)
    assert.equal(h.isReplying.value, false)
    assert.deepEqual(h.errors, ['Failed to save assistant message'])
    assert.equal(h.turns.length, 0, 'unsaved output must not start follow-up requests')
    assert.equal(h.requests.length, 0, 'a persistence error must not trigger a completion retry')
  })
}

test('a live host approval reaches the composer while the tool is still running', async t => {
  const h = setup(t, 'agent')
  hostApproval.clearComposerApproval()
  h.send('tool_call', '', false, { tool_call_id: 'call-1', tool_name: 'shell_exec', arguments: { command: 'rm a.txt' } })
  h.send('tool_approval_required', 'MCP tool requires human approval', true, {
    pending_id: 'pending-1', kind: 'host_command', tool_call_id: 'call-1',
    host: { reason: 'delete', command: 'rm a.txt', allow_session: true },
  })
  await h.flush()
  assert.equal(hostApproval.pendingComposerApprovals.value[0]?.pending_id, 'pending-1')
  h.send('tool_approval_required', 'MCP tool requires human approval', true, {
    pending_id: 'pending-2', kind: 'host_command', tool_call_id: 'call-2',
    host: { reason: 'delete', command: 'rm b.txt', allow_session: true },
  })
  await h.flush()
  assert.deepEqual(hostApproval.pendingComposerApprovals.value.map((item) => item.pending_id), ['pending-1', 'pending-2'])
  h.send('tool_approval_resolved', '', true, { pending_id: 'pending-1', approved: true, scope: 'once' })
  await h.flush()
  assert.deepEqual(hostApproval.pendingComposerApprovals.value.map((item) => item.pending_id), ['pending-2'])
})

test('a model review stays in the timeline and never reaches the composer', async t => {
  const h = setup(t, 'agent')
  hostApproval.clearComposerApproval()
  h.send('tool_approval_required', '', true, {
    pending_id: 'review-1', kind: 'host_command', tool_call_id: 'call-1',
    host: { reason: 'delete', command: 'rm ~/Desktop/a.txt', reviewer: 'model', allow_session: false },
  })
  await h.flush()
  assert.deepEqual(hostApproval.pendingComposerApprovals.value, [])
})

test('ordinary completion waits for the buffered typewriter before recovering images', async t => {
  const h = setup(t, 'ordinary')
  h.revealed.value = 0
  h.send('answer', h.answer)
  await h.render()
  h.send('answer', '', true)
  h.persist()
  h.send('complete', '', true, { final_content: h.answer })
  await h.flush()
  assert.equal(h.requests.length, 1)
  h.revealed.value = h.answer.length
  await h.flush()
  assert.equal(h.requests.length, 2)
  assert.match(h.img.src, /^blob:/)
})

test('corrected message IDs reauthorize images without requiring completion', async t => {
  const h = setup(t, 'ordinary')
  h.send('answer', h.answer)
  await h.render()
  h.persist()
  h.message.assistant_message_id = 'corrected'
  await h.flush()
  assert.equal(h.requests.length, 2)
  assert.ok(h.requests[1].url.startsWith('/api/v1/sessions/session/messages/corrected/files?'))
  assert.match(h.img.src, /^blob:/)
})

test('completion retries preserve the embed authentication plane', async t => {
  const h = setup(t, 'ordinary')
  setDefaultProtectedFileAccess({ mode: 'embed', channelId: 'channel', token: 'embed-token' })
  h.send('answer', h.answer)
  await h.render()
  h.send('answer', '', true)
  h.persist()
  h.send('complete', '', true, { final_content: h.answer })
  await h.flush()
  assert.equal(h.requests.length, 2)
  assert.ok(h.requests.every(request => request.url.startsWith('/api/v1/embed/channel/files?')))
  assert.deepEqual(h.requests[1].headers, { Authorization: 'Embed embed-token' })
  assert.match(h.img.src, /^blob:/)
})
