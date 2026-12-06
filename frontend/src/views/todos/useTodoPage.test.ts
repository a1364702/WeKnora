import assert from 'node:assert/strict'
import { test } from 'node:test'
import { effectScope, nextTick, ref } from 'vue'
import type { Todo, todoApi } from '@/api/todos'
import { todoReminderState, toLocalReminder, useTodoPage } from './useTodoPage'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((accept, decline) => { resolve = accept; reject = decline })
  return { promise, resolve, reject }
}

function task(id: string): Todo {
  return {
    id, title: id, notes: '', source_url: '', due_date: null,
    status: 'pending', revision: 1, created_at: '', updated_at: '',
  }
}

function setup(overrides: Partial<typeof todoApi> = {}, deepLink = '', initialAccountId = 'person') {
  const accountId = ref(initialAccountId)
  const link = ref(deepLink)
  const scope = effectScope()
  const api: typeof todoApi = {
    async list() { return [] },
    async detail(id) { return task(id) },
    async create() { return task('created') },
    async update(id) { return task(id) },
    ...overrides,
  }
  const page = scope.run(() => useTodoPage(accountId, link, 'Asia/Shanghai', api))!
  return { accountId, link, scope, page }
}

test('switching views ignores a slow list and uses the browser timezone', async (context) => {
  const inbox = deferred<Todo[]>()
  const calls: Parameters<typeof todoApi.list>[0][] = []
  const { page, scope } = setup({
    async list(params) {
      calls.push(params)
      return params.view === 'inbox' ? inbox.promise : [task('today')]
    },
  })
  context.after(() => scope.stop())
  page.selectView('today')
  await nextTick()
  inbox.resolve([task('stale')])
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(page.todos.value.map(todo => todo.id), ['today'])
  assert.deepEqual(calls.map(({ view, timezone }) => [view, timezone]), [
    ['inbox', 'Asia/Shanghai'], ['today', 'Asia/Shanghai'],
  ])
})

test('pagination retries the same offset without dropping existing rows', async (context) => {
  const offsets: number[] = []
  const { page, scope } = setup({
    async list({ limit, offset }) {
      offsets.push(offset)
      if (!offset) return Array.from({ length: limit }, (_, index) => task(String(index)))
      if (offsets.length === 2) throw new Error('Temporary error')
      return [task('last')]
    },
  })
  context.after(() => scope.stop())
  await nextTick()
  await page.load(true)
  assert.equal(page.todos.value.length, 50)
  assert.ok(page.listError.value)
  await page.load(true)
  assert.deepEqual(offsets, [0, 50, 50])
  assert.equal(page.todos.value.at(-1)?.id, 'last')
  assert.equal(page.hasMore.value, false)
})

test('changing the reminder link ignores the previous detail and loads a task outside the list', async (context) => {
  const stale = deferred<Todo>()
  const { link, page, scope } = setup({
    async detail(id) { return id === 'old' ? stale.promise : task(id) },
  }, 'old')
  context.after(() => scope.stop())
  link.value = 'new'
  await nextTick()
  stale.resolve(task('old'))
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(page.linkedTodo.value?.id, 'new')
  assert.deepEqual(page.todos.value, [])
})

test('a late linked detail cannot replace a newer list row or its reminder state', async (testContext) => {
  const detail = deferred<Todo>()
  const newer = { ...task('linked'), title: 'Updated', revision: 2, reminder_sent_at: '2026-12-05T09:00:00Z' }
  const { page, scope } = setup({
    async detail() { return detail.promise },
    async list({ view }) { return view === 'inbox' ? [newer, task('other')] : [] },
  }, 'linked')
  testContext.after(() => scope.stop())
  await new Promise(resolve => setImmediate(resolve))
  detail.resolve({ ...task('linked'), title: 'Updated', revision: 2, reminder_sent_at: null })
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(page.visibleTodos.value, [newer, task('other')])
  page.selectView('today')
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(page.visibleTodos.value, [newer])
})

test('switching views revalidates the linked task and discards it when deleted', async (testContext) => {
  const staleList = deferred<Todo[]>()
  const notFound = { $httpStatus: 404 }
  let deleted = false
  const { page, scope } = setup({
    async detail(id) {
      if (deleted) throw notFound
      return task(id)
    },
    async list({ view }) { return view === 'inbox' ? [] : staleList.promise },
  }, 'linked')
  testContext.after(() => scope.stop())
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(page.linkedTodo.value?.id, 'linked')
  deleted = true
  page.selectView('today')
  await new Promise(resolve => setImmediate(resolve))
  staleList.resolve([task('linked'), task('other')])
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(page.visibleTodos.value, [task('other')])
  assert.equal(page.linkedTodo.value, null)
  assert.equal(page.linkedError.value, notFound)
  assert.equal(page.linkedLoading.value, false)
})

test('a write returning 404 removes the row and invalidates an in-flight linked detail', async (testContext) => {
  const staleDetail = deferred<Todo>()
  const notFound = { status: 404 }
  let deleted = false
  const { page, scope } = setup({
    async detail() { return staleDetail.promise },
    async list() { return deleted ? [task('other')] : [task('linked'), task('other')] },
  }, 'linked')
  testContext.after(() => scope.stop())
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(page.visibleTodos.value[0]?.id, 'linked')
  await page.write(async () => {
    deleted = true
    throw notFound
  }, () => assert.fail('write should not succeed'), error => assert.equal(error, notFound), 'linked')
  staleDetail.resolve(task('linked'))
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(page.visibleTodos.value, [task('other')])
  assert.equal(page.linkedError.value, notFound)
})

test('a due date change only clears the old reminder, not a replacement', () => {
  const todo = { ...task('linked'), due_date: '2026-12-05', remind_at: '2026-12-05T09:00:00Z' }
  const original = toLocalReminder(todo.remind_at)
  const replacement = toLocalReminder('2026-12-06T09:00:00Z')
  assert.equal(todoReminderState(todo, todo.due_date, original).clearsOldReminder, false)
  assert.equal(todoReminderState(todo, '2026-12-06', original).clearsOldReminder, true)
  assert.equal(todoReminderState(todo, '2026-12-06', '').clearsOldReminder, true)
  assert.equal(todoReminderState(todo, '2026-12-06', replacement).clearsOldReminder, false)
  assert.equal(todoReminderState({ ...todo, status: 'completed' }, todo.due_date, original).completed, true)
})

test('an already-triggered reminder needs a new time to opt into IM, but not to opt out', () => {
  const todo = { ...task('linked'), remind_at: '2026-12-05T09:00:00Z', reminder_sent_at: '2026-12-05T09:00:05Z' }
  const original = toLocalReminder(todo.remind_at)
  const replacement = toLocalReminder('2026-12-06T09:00:00Z')
  assert.equal(todoReminderState(todo, '', original).cannotEnableIM, true)
  assert.equal(todoReminderState(todo, '', replacement).cannotEnableIM, false)
  assert.equal(todoReminderState({ ...todo, remind_via_im: true }, '', original).cannotEnableIM, false)
  assert.equal(todoReminderState({ ...todo, reminder_sent_at: null }, '', original).cannotEnableIM, false)
})

test('a direct link resolves once the account becomes ready', async (testContext) => {
  const { accountId, page, scope } = setup({}, 'linked', '')
  testContext.after(() => scope.stop())
  assert.equal(page.linkedLoading.value, false)
  accountId.value = 'person'
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(page.linkedTodo.value?.id, 'linked')
})

test('a write and linked detail from the previous account cannot change the new account state', async (testContext) => {
  const previousDetail = deferred<Todo>()
  const previousWrite = deferred<Todo>()
  const currentWrite = deferred<Todo>()
  const { accountId, page, scope } = setup({
    async detail() { return previousDetail.promise },
    async list() { return [task('list')] },
  }, 'old')
  testContext.after(() => scope.stop())
  let signal: AbortSignal | undefined
  let callbacks = 0
  const count = () => { callbacks++ }
  const staleWrite = page.write(requestSignal => {
    signal = requestSignal
    return previousWrite.promise
  }, count, count)
  accountId.value = 'other'
  assert.equal(signal?.aborted, true)
  assert.equal(page.linkedId.value, '')
  const newWrite = page.write(() => currentWrite.promise, count, count)
  previousDetail.resolve(task('old'))
  previousWrite.reject({ status: 409 })
  await staleWrite
  assert.equal(page.linkedTodo.value, null)
  assert.equal(page.writing.value, true)
  assert.equal(callbacks, 0)
  currentWrite.resolve(task('new'))
  await newWrite
  assert.equal(callbacks, 1)
  assert.equal(page.writing.value, false)
})
