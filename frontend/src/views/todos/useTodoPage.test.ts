import assert from 'node:assert/strict'
import { test } from 'node:test'
import { effectScope, nextTick, ref } from 'vue'
import type { Todo, todoApi } from '@/api/todos'
import { useTodoPage } from './useTodoPage'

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

function setup(overrides: Partial<typeof todoApi> = {}, deepLink = '', initialContext = 'person:workspace-1') {
  const context = ref(initialContext)
  const link = ref(deepLink)
  const scope = effectScope()
  const api: typeof todoApi = {
    async list() { return [] },
    async detail(id) { return task(id) },
    async create() { return task('created') },
    async update(id) { return task(id) },
    ...overrides,
  }
  const page = scope.run(() => useTodoPage(context, link, 'Asia/Shanghai', api))!
  return { context, link, scope, page }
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

test('a direct link resolves once the initial workspace becomes ready', async (testContext) => {
  const { context, page, scope } = setup({}, 'linked', '')
  testContext.after(() => scope.stop())
  assert.equal(page.linkedLoading.value, false)
  context.value = 'person:workspace-1'
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(page.linkedTodo.value?.id, 'linked')
})

test('a write and linked detail from the previous workspace cannot change the new workspace state', async (testContext) => {
  const previousDetail = deferred<Todo>()
  const previousWrite = deferred<Todo>()
  const currentWrite = deferred<Todo>()
  const { context, page, scope } = setup({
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
  context.value = 'person:workspace-2'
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
