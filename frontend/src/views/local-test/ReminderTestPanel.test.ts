import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import axios, { type InternalAxiosRequestConfig } from 'axios'
import type { Todo, deleteTodo, todoApi } from '@/api/todos'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import { todoErrorStatus } from '../todos/useTodoPage'

const task: Todo = {
  id: 'test-todo', title: 'test', notes: '', due_date: null, status: 'pending',
  revision: 1, source_url: '', created_at: '', updated_at: '', remind_via_im: true,
}
const userId = 'user'
const tenantId = 7
const key = `weknora:reminder-test:${userId}:${tenantId}`

function setup(
  context: TestContext,
  api: Partial<Pick<typeof todoApi, 'create' | 'detail'> & { remove: typeof deleteTodo }> = {},
  storage = new Map<string, string>(),
  render = false,
) {
  const create = context.mock.fn<typeof todoApi.create>(api.create ?? (async () => task))
  const detail = context.mock.fn<typeof todoApi.detail>(api.detail ?? (async () => task))
  const remove = context.mock.fn<typeof deleteTodo>(api.remove ?? (async () => {}))
  const warn = context.mock.fn<Console['warn']>()
  let locale = ''
  const harness = fixture(context, {
    getItem: key => storage.get(key) ?? null,
    setItem: (key, value) => { storage.set(key, value) },
    removeItem: key => { storage.delete(key) },
  }, {
    clock: Date.parse('2026-12-05T10:00:00Z'),
    globals: { console: { warn } },
    tags: { 't-button': 'button', 't-tag': 'span' },
  })
  const mount = (props = { userId, tenantId }) => harness.component(new URL('./ReminderTestPanel.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (value: string) => locale + value }) },
    '@/api/todos': { todoApi: { create, detail }, deleteTodo: remove },
    '@/utils': { generateRandomString: () => 'nonce' },
    '@/views/todos/useTodoPage': { todoErrorStatus },
  }, props, render)
  return { mount, create, detail, remove, storage, warn, setLocale: (value: string) => { locale = value } }
}

test('triggers a reminder, reads acknowledgment with GET, and cleans up', async context => {
  let confirmedAt: string | undefined
  const { mount, create, detail, remove, storage } = setup(context, {
    detail: async () => ({ ...task, reminder_sent_at: '2026-12-05T10:00:00Z', reminder_confirmed_at: confirmedAt }),
  })
  const { vm } = mount()

  await vm.start()
  await vm.start()
  assert.equal(create.mock.calls.length, 1)
  const [input,, account, workspace] = create.mock.calls[0]!.arguments
  assert.deepEqual([account, workspace], [userId, tenantId])
  assert.equal(input.remind_via_im, true)
  assert.equal(input.notes, 'localTest.reminder.testNotes')
  assert.equal(input.idempotency_key, 'local-test:nonce')
  assert.ok(Date.parse(input.remind_at!) <= Date.now())
  context.mock.timers.tick(3000)
  await flush()
  assert.ok(vm.todo.reminder_sent_at)
  assert.equal(vm.todo.reminder_confirmed_at, undefined)
  confirmedAt = '2026-12-05T10:00:15Z'
  context.mock.timers.tick(3000)
  await flush()
  assert.equal(vm.todo.reminder_confirmed_at, confirmedAt)
  context.mock.timers.tick(3000)
  await flush()
  assert.equal(detail.mock.calls.length, 2)
  assert.equal(detail.mock.calls[0]!.arguments[2], userId)
  await vm.stop()
  const [id, revision,, stopScope] = remove.mock.calls[0]!.arguments
  assert.deepEqual([id, revision, stopScope], [task.id, task.revision, userId])
  assert.equal(vm.todo, null)
  assert.equal(storage.size, 0)
})

test('recovers a pending POST after unmount and an edit, only in the same user and workspace', async context => {
  let resolveFirst!: (value: Todo) => void
  const original = new Promise<Todo>(resolve => { resolveFirst = resolve })
  const edited = { ...task, title: 'edited in Todos', revision: 2, status: 'completed' as const, remind_via_im: false }
  let calls = 0
  const testPanel = setup(context, { create: () => ++calls === 1 ? original : Promise.resolve(edited) })
  const first = testPanel.mount()
  const creating = first.vm.start()
  const record = testPanel.storage.get(key)
  assert.ok(record)
  first.close()
  assert.ok(testPanel.create.mock.calls[0]!.arguments[1].aborted)
  resolveFirst(task)
  await creating
  assert.equal(testPanel.storage.get(key), record)

  testPanel.mount({ userId: 'other', tenantId }).close()
  testPanel.mount({ userId, tenantId: 8 }).close()
  assert.equal(testPanel.create.mock.callCount(), 1)
  assert.equal(testPanel.detail.mock.callCount(), 0)
  testPanel.setLocale('changed locale: ')
  context.mock.timers.tick(1000)
  const recovered = testPanel.mount()
  await flush()
  assert.equal(testPanel.create.mock.callCount(), 2)
  const [payload,, account, workspace] = testPanel.create.mock.calls[1]!.arguments
  assert.equal(JSON.stringify(payload), JSON.stringify(testPanel.create.mock.calls[0]!.arguments[0]))
  assert.deepEqual([account, workspace], [userId, tenantId])
  assert.equal(recovered.vm.todo.title, edited.title)
  assert.equal(recovered.vm.status, 'inactive')
  context.mock.timers.tick(6000)
  assert.equal(testPanel.detail.mock.callCount(), 0)
  await recovered.vm.stop()
  assert.equal(testPanel.remove.mock.calls[0]!.arguments[1], edited.revision)
  assert.equal(testPanel.storage.size, 0)
})

test('a lost creation response exposes retry and preserves the idempotent payload', async context => {
  let attempts = 0
  const { mount, create } = setup(context, {
    create: async () => { if (++attempts < 3) throw new Error('response lost'); return task },
  }, undefined, true)
  const first = mount()
  await first.vm.start()
  first.close()
  const { find, vm } = mount()
  await flush()
  assert.equal(vm.operationError, 'localTest.reminder.creationFailed')
  const retry = find(node => node.tag === 'button' && !!find(child => child.text.includes('localTest.reminder.recover'), node))
  assert.ok(retry)
  await (retry.props.onClick as () => Promise<void>)()
  assert.equal(vm.savedId, task.id)
  assert.equal(create.mock.callCount(), 3)
  for (const call of create.mock.calls) {
    assert.equal(JSON.stringify(call.arguments[0]), JSON.stringify(create.mock.calls[0]!.arguments[0]))
  }
})

test('a stop failure survives successful reads and retry uses the edited revision', async context => {
  let attempts = 0
  const { mount, detail, remove, storage, warn } = setup(context, {
    detail: async () => ({ ...task, revision: 2 }),
    remove: async () => {
      if (++attempts === 1) throw { status: 409, message: 'private note', config: { data: task } }
    },
  })
  const { vm } = mount()
  await vm.start()
  await vm.stop()
  await flush()
  assert.equal(detail.mock.callCount(), 1)
  assert.equal(vm.todo.revision, 2)
  assert.equal(vm.operationError, 'localTest.reminder.stopFailed')
  assert.equal(warn.mock.callCount(), 1)
  const [message, diagnostic] = warn.mock.calls[0]!.arguments
  assert.equal(message, '[ReminderTestPanel] 操作失败')
  assert.deepEqual({ ...diagnostic }, { stage: 'stop', status: 409 })
  context.mock.timers.tick(3000)
  await flush()
  assert.equal(detail.mock.callCount(), 2)
  assert.equal(vm.operationError, 'localTest.reminder.stopFailed')
  await vm.stop()
  assert.equal(remove.mock.calls[1]!.arguments[1], 2)
  assert.equal(vm.operationError, '')
  assert.equal(storage.size, 0)
})

test('polling pauses at its persisted deadline and the status can still be refreshed manually', async context => {
  const storage = new Map<string, string>()
  const { mount, create, detail } = setup(context, {}, storage, true)
  storage.set(key, JSON.stringify({ id: task.id, pollUntil: Date.now() + 7000 }))
  const first = mount()
  await flush()
  assert.ok(first.find(node => node.text.includes('localTest.reminder.bindingRequired')))
  context.mock.timers.tick(3000)
  await flush()
  assert.equal(detail.mock.callCount(), 2)
  first.close()
  const { find, vm } = mount()
  await flush()
  context.mock.timers.tick(3000)
  await flush()
  assert.equal(detail.mock.callCount(), 4)
  context.mock.timers.tick(1000)
  await flush()
  assert.equal(vm.status, 'pollingPaused')
  context.mock.timers.tick(60_000)
  await flush()
  assert.equal(detail.mock.callCount(), 4)
  const refresh = find(node => node.tag === 'button' && !!find(child => child.text.includes('localTest.reminder.refresh'), node))
  assert.ok(refresh)
  await (refresh.props.onClick as () => Promise<void>)()
  assert.equal(detail.mock.callCount(), 5)
  assert.equal(vm.status, 'pollingPaused')
  assert.equal(create.mock.callCount(), 0)
})

test('local IM reminder creation never dispatches or retries in a different workspace or account', async context => {
  const identity = new Map([
    ['weknora_user', '{"id":"user"}'],
    ['weknora_tenant', '{"id":7}'],
    ['weknora_token', 'old-token'],
  ])
  const adapter = context.mock.fn(async (config: InternalAxiosRequestConfig) => {
    if (config.headers.Authorization === 'Bearer old-token') throw { config, response: { status: 401 } }
    return { status: 200, statusText: 'OK', headers: {}, config, data: { success: true, data: task } }
  })
  let changeWorkspaceWhileRefreshing = true
  const refreshAccessTokenShared = context.mock.fn(async () => {
    if (changeWorkspaceWhileRefreshing) access.setRequestIdentity(userId, 8)
    identity.set('weknora_token', 'renewed-token')
    return 'renewed-token'
  })
  const harness = fixture(context, {
    getItem: key => identity.get(key) ?? null,
    setItem: (key, value) => { identity.set(key, value) },
    removeItem: key => { identity.delete(key) },
  })
  const access = harness.evaluate(
    readFileSync(new URL('../../utils/requestContext.ts', import.meta.url), 'utf8'),
    {},
  )
  access.setRequestIdentity(userId, tenantId)
  const request = harness.evaluate(readFileSync(new URL('../../utils/request.ts', import.meta.url), 'utf8'), {
    './requestContext': access,
    axios: { create: () => axios.create({ adapter }), CanceledError: axios.CanceledError },
    './index': { generateRandomString: () => 'nonce' },
    '@/i18n': { global: { t: String } },
    './api-base': { getApiBaseUrl: () => '' },
    './uploadLimit': {},
    './requestTimeouts': { isTimeoutError: () => false },
    './authRefresh': { isEmbedPage: () => false, refreshAccessTokenShared },
  })
  const { todoApi: api } = harness.evaluate(readFileSync(new URL('../../api/todos.ts', import.meta.url), 'utf8'), {
    '@/utils/request': request,
  }) as typeof import('../../api/todos')
  const { signal } = new AbortController()
  const create = () => api.create({ title: 'test', idempotency_key: 'nonce' }, signal, userId, tenantId)
  await assert.rejects(create)
  assert.equal(adapter.mock.callCount(), 1)
  assert.equal(refreshAccessTokenShared.mock.callCount(), 1)
  await assert.rejects(create)
  assert.equal(adapter.mock.callCount(), 1)
  access.setRequestIdentity(userId, tenantId)
  identity.set('weknora_user', '{"id":"other"}')
  await assert.rejects(create)
  assert.equal(adapter.mock.callCount(), 1)

  identity.set('weknora_user', '{"id":"user"}')
  identity.set('weknora_token', 'old-token')
  changeWorkspaceWhileRefreshing = false
  assert.equal((await create()).id, task.id)
  assert.equal(adapter.mock.callCount(), 3)
  assert.equal(adapter.mock.calls[2]!.arguments[0].headers.get('X-Tenant-ID'), '7')
})
