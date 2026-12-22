import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import axios, { type InternalAxiosRequestConfig } from 'axios'
import { reactive, ref, watchEffect } from 'vue'
import type { Todo, todoApi } from '@/api/todos'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import * as todoPage from './useTodoPage'

const reloadEvent = 'weknora:todo-before-tenant-reload'
const task: Todo = {
  id: 'todo', title: 'Task', notes: '', due_date: '2026-12-05', remind_at: '2026-12-05T09:00:00Z',
  remind_via_im: true, status: 'pending', revision: 1, source_url: '', created_at: '', updated_at: '',
}

async function editor(t: TestContext, todo: Todo) {
  const update = t.mock.fn(async (_id: string, _fields: Parameters<typeof todoApi.update>[1]) => todo)
  const { vm } = fixture(t).component(new URL('./TodoList.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: String, locale: ref('en-US') }) },
    'vue-router': { useRoute: () => ({ name: 'todoList', query: {} }), useRouter: () => ({}) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/api/todos': { todoApi: { list: async () => [], update } },
    '@/stores/auth': { useAuthStore: () => ({ isLoggedIn: true, currentUserId: 'user', effectiveTenantId: 1 }) },
    '@/utils': {},
    '@/utils/tenantSwitch': { TODO_BEFORE_TENANT_RELOAD: reloadEvent },
    './useTodoPage': todoPage,
  })
  await flush()
  vm.openEditor(todo)
  return { vm, update }
}

test('changing the due date clears the visible reminder and saves that removal', async t => {
  const { vm, update } = await editor(t, task)
  vm.updateDue('2026-12-06')
  assert.equal(vm.draft.reminder, '')
  assert.equal(vm.reminderState.clearsOldReminder, true)
  vm.updateDue(task.due_date)
  assert.equal(vm.draft.reminder, todoPage.toLocalReminder(task.remind_at))
  vm.updateDue('2026-12-06')
  vm.save()
  await flush()
  assert.equal(update.mock.calls[0]?.arguments[1].remind_at, '')
  assert.equal(update.mock.calls[0]?.arguments[1].remind_via_im, undefined)
})

test('editing a completed task does not submit reminder fields', async t => {
  const { vm, update } = await editor(t, { ...task, status: 'completed' })
  assert.equal(vm.reminderState.completed, true)
  vm.updateDue('2026-12-06')
  vm.save()
  await flush()
  const fields = update.mock.calls[0]?.arguments[1]
  assert.equal(fields?.due_date, '2026-12-06')
  assert.equal(fields?.remind_at, undefined)
  assert.equal(fields?.remind_via_im, undefined)
})

function scopedPage(t: TestContext, switchAt?: 'account-before-refresh' | 'account-during-refresh' | 'tenant-during-refresh' | 'tenant-cleared' | 'never') {
  const storage = new Map([
    ['weknora_user', '{"id":"user"}'], ['weknora_tenant', '{"id":6}'],
    ['weknora_selected_tenant_id', '7'], ['weknora_token', 'initial-token'],
  ])
  const auth = reactive({
    isLoggedIn: true,
    currentUserId: 'user',
    effectiveTenantId: 7 as number | null,
  })
  const route = reactive({ name: 'todoList', query: { todoId: task.id } })
  let deleted = false
  let loseNextCreateResponse = false
  let nonce = 0
  const adapter = t.mock.fn(async (config: InternalAxiosRequestConfig) => {
    if (config.method === 'post' && loseNextCreateResponse) {
      loseNextCreateResponse = false
      throw { config }
    }
    const removing = config.method === 'delete'
    if ((removing || config.method === 'post') && switchAt && config.headers.get('Authorization') === 'Bearer initial-token') {
      if (switchAt === 'account-before-refresh') storage.set('weknora_user', '{"id":"other"}')
      throw { config, response: { status: 401 } }
    }
    if (removing) deleted = true
    const isList = config.method === 'get' && config.url === '/api/v1/todos'
    return {
      config, status: removing ? 204 : 200, statusText: 'OK', headers: {},
      data: removing ? undefined : { success: true, data: isList ? (deleted ? [] : [task]) : task },
    }
  })
  const refresh = t.mock.fn(async () => {
    if (switchAt === 'tenant-during-refresh') auth.effectiveTenantId = 8
    if (switchAt === 'tenant-cleared') auth.effectiveTenantId = null
    if (switchAt === 'account-during-refresh') storage.set('weknora_user', '{"id":"other"}')
    storage.set('weknora_token', 'renewed-token')
    return 'renewed-token'
  })
  const harness = fixture(t, {
    getItem: key => storage.get(key) ?? null,
    setItem: (key, value) => { storage.set(key, value) },
    removeItem: key => { storage.delete(key) },
  })
  const context = harness.evaluate(
    readFileSync(new URL('../../utils/requestContext.ts', import.meta.url), 'utf8'),
    {},
  )
  const stop = watchEffect(() => {
    context.setRequestIdentity(auth.currentUserId, auth.effectiveTenantId)
  }, { flush: 'sync' })
  t.after(stop)
  const request = harness.evaluate(readFileSync(new URL('../../utils/request.ts', import.meta.url), 'utf8'), {
    './requestContext': context,
    axios: { create: () => axios.create({ adapter }), CanceledError: axios.CanceledError },
    './index': { generateRandomString: () => 'nonce' },
    '@/i18n': { global: { t: String } },
    './api-base': { getApiBaseUrl: () => '' },
    './uploadLimit': {},
    './requestTimeouts': { isTimeoutError: () => false },
    './authRefresh': { isEmbedPage: () => false, refreshAccessTokenShared: refresh },
  })
  const api = harness.evaluate(readFileSync(new URL('../../api/todos.ts', import.meta.url), 'utf8'), { '@/utils/request': request })
  const location = {
    pathname: '/app/weknora/platform/todos', href: '/app/weknora/platform/todos?todoId=todo#reminder', reload: t.mock.fn(),
  }
  Object.assign(harness.window, { location })
  const tenantSwitch = harness.evaluate(readFileSync(new URL('../../utils/tenantSwitch.ts', import.meta.url), 'utf8'), {
    '@/api/auth': {}, '@/utils/api-base': { getApiBaseUrl: () => '/app/weknora' },
  })
  const mount = () => harness.component(new URL('./TodoList.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: String, locale: ref('en-US') }) },
    'vue-router': { useRoute: () => route, useRouter: () => ({}) },
    'tdesign-vue-next': { MessagePlugin: { error() {} } },
    '@/api/todos': api,
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils': { generateRandomString: () => `create-key-${++nonce}` },
    '@/utils/tenantSwitch': tenantSwitch,
    './useTodoPage': todoPage,
  })
  const requests = () => adapter.mock.calls.map(call => call.arguments[0])
  return {
    ...mount(), mount, auth, storage, requests, refresh, location, navigate: tenantSwitch.navigateAfterTenantSwitch,
    loseCreateResponse: () => { loseNextCreateResponse = true },
  }
}

async function saveNewTodo(vm: ReturnType<typeof scopedPage>['vm'], withReminder = false) {
  vm.openEditor()
  vm.draft.title = 'New task'
  if (withReminder) vm.draft.reminder = '2030-01-15T09:00'
  vm.save()
  await flush()
}

test('ordinary Todo actions dispatch all routes with the active account', async t => {
  const { vm, requests } = scopedPage(t)
  await flush()
  assert.equal(vm.linkedTodo?.id, task.id)
  await saveNewTodo(vm)
  vm.openEditor(task)
  vm.draft.title = 'Edited task'
  vm.save()
  await flush()
  await vm.toggleStatus(task)
  vm.confirmDelete(task)
  await vm.removeTodo()
  await flush()

  const calls = requests()
  assert.ok(calls.some(c => c.method === 'get' && c.url === '/api/v1/todos'))
  assert.ok(calls.some(c => c.method === 'get' && c.url === '/api/v1/todos/todo'))
  assert.equal(calls.find(c => c.method === 'post')?.url, '/api/v1/todos')
  assert.deepEqual(calls.filter(c => c.method === 'patch').map(c => [c.url, JSON.parse(c.data).revision]), [
    ['/api/v1/todos/todo', task.revision], ['/api/v1/todos/todo', task.revision],
  ])
  const deletion = calls.find(c => c.method === 'delete')
  assert.equal(deletion?.url, '/api/v1/todos/todo')
  assert.equal(deletion?.params.revision, task.revision)
  assert.deepEqual(vm.visibleTodos, [])
  for (const call of calls) {
    assert.equal(call.expectedUserId, 'user')
    assert.equal(call.expectedTenantId, undefined)
    assert.equal(call.headers.get('X-Tenant-ID'), '7')
    assert.equal(call.headers.get('Authorization'), 'Bearer initial-token')
  }
})

for (const [switchAt, retryTenant] of [
  ['never', '7'], ['tenant-during-refresh', '8'], ['tenant-cleared', undefined],
] as const) {
  test(`a Todo with a reminder has no workspace fence during refresh (${switchAt})`, async t => {
    const { vm, requests, refresh } = scopedPage(t, switchAt)
    await flush()

    await saveNewTodo(vm, true)

    const creates = requests().filter(call => call.method === 'post')
    assert.equal(refresh.mock.callCount(), 1)
    assert.equal(creates.length, 2)
    assert.deepEqual(creates.map(call => [call.expectedTenantId, call.headers.get('X-Tenant-ID')]),
      [[undefined, '7'], [undefined, retryTenant]])
    const payload = JSON.parse(creates[0]!.data)
    assert.equal(payload.remind_at, new Date('2030-01-15T09:00').toISOString())
    assert.equal(payload.remind_via_im, undefined)
    assert.equal(creates[1]!.headers.get('Authorization'), 'Bearer renewed-token')
    assert.equal(creates[1]!.data, creates[0]!.data)
  })
}

test('其他标签页切换空间不改变本页创建个人待办的请求头', async t => {
  const { vm, storage, requests } = scopedPage(t)
  await flush()
  storage.set('weknora_selected_tenant_id', '8')

  await saveNewTodo(vm, true)

  const create = requests().find(call => call.method === 'post')
  assert.equal(create?.headers.get('X-Tenant-ID'), '7')
  assert.equal(vm.editorVisible, false)
})

test('a storage-only account switch blocks every ordinary Todo route before dispatch', async t => {
  const { vm, storage, requests, refresh } = scopedPage(t)
  await flush()
  const initialCount = requests().length
  storage.set('weknora_user', '{"id":"other"}')
  await vm.load()
  await vm.loadLinked()
  await saveNewTodo(vm)
  vm.openEditor(task)
  vm.save()
  await flush()
  await vm.toggleStatus(task)
  vm.confirmDelete(task)
  await vm.removeTodo()
  assert.equal(requests().length, initialCount)
  assert.equal(refresh.mock.callCount(), 0)
})

test('a same-account workspace switch keeps linked state, a draft, and pending delete', async t => {
  const { vm, auth, storage, requests } = scopedPage(t)
  await flush()
  vm.confirmDelete(task)
  vm.openEditor(task)
  vm.draft.title = 'Unsaved title'
  vm.draft.reminder = '2030-01-15T09:00'
  const initialCount = requests().length
  storage.set('weknora_selected_tenant_id', '8')
  await vm.loadLinked()
  assert.equal(requests().at(-1)?.headers.get('X-Tenant-ID'), '7')
  auth.effectiveTenantId = 8
  await flush()
  assert.equal(requests().length, initialCount + 1)
  assert.equal(vm.linkedTodo.id, task.id)
  assert.equal(vm.editorVisible, true)
  assert.equal(vm.draft.title, 'Unsaved title')
  assert.equal(vm.pendingDelete.todo.id, task.id)
  vm.save()
  await flush()
  const update = requests().find(call => call.method === 'patch')
  assert.ok(update)
  assert.equal(JSON.parse(update.data).remind_at, new Date('2030-01-15T09:00').toISOString())
  assert.equal(JSON.parse(update.data).remind_via_im, undefined)
  assert.equal(update.expectedTenantId, undefined)
  assert.equal(update.headers.get('X-Tenant-ID'), '8')
  await vm.removeTodo()
  assert.equal(requests().find(call => call.method === 'delete')?.headers.get('X-Tenant-ID'), '8')
})

test('switching accounts clears a pending delete and an open draft', async t => {
  const { vm, auth, storage, requests } = scopedPage(t)
  await flush()
  vm.confirmDelete(task)
  vm.openEditor(task)
  storage.set('weknora_user', '{"id":"other"}')
  auth.currentUserId = 'other'
  await vm.removeTodo()
  await flush()
  assert.equal(vm.pendingDelete, null)
  assert.equal(vm.editorVisible, false)
  assert.equal(vm.draft.title, '')
  assert.equal(vm.linkedId, '')
  assert.equal(requests().some(c => c.method === 'delete'), false)
  assert.equal(requests().at(-1)?.expectedUserId, 'other')
})

for (const [switchAt, refreshCount, deleteCount, retryTenant] of [
  ['account-before-refresh', 0, 1], ['account-during-refresh', 1, 1],
  ['tenant-during-refresh', 1, 2, '8'], ['tenant-cleared', 1, 2, undefined], ['never', 1, 2, '7'],
] as const) {
  test(`ordinary Todo delete with scope switch at ${switchAt} fences 401 retry`, async t => {
    const { vm, requests, refresh } = scopedPage(t, switchAt)
    await flush()
    vm.confirmDelete(task)
    await vm.removeTodo()
    const deletions = requests().filter(c => c.method === 'delete')
    assert.equal(refresh.mock.callCount(), refreshCount)
    assert.equal(deletions.length, deleteCount)
    if (deleteCount === 2) {
      assert.equal(deletions[1]?.expectedUserId, 'user')
      assert.equal(deletions[1]?.headers.get('X-Tenant-ID'), retryTenant)
      assert.equal(deletions[1]?.headers.get('Authorization'), 'Bearer renewed-token')
    }
  })
}

test('a create draft retries the same idempotent payload after switching workspaces', async t => {
  const { vm, auth, mount, navigate, close, requests, loseCreateResponse } = scopedPage(t)
  await flush()
  loseCreateResponse()
  await saveNewTodo(vm)
  assert.ok(vm.editorError)
  auth.effectiveTenantId = 8
  navigate()
  close()
  const reopened = mount()
  await flush()
  assert.equal(reopened.vm.editorVisible, true)
  reopened.vm.save()
  await flush()
  const creates = requests().filter(call => call.method === 'post')
  assert.equal(creates.length, 2)
  assert.equal(creates[1]!.data, creates[0]!.data)
  assert.equal(creates[1]!.headers.get('X-Tenant-ID'), '8')
  assert.equal(reopened.vm.editorVisible, false)
})

for (const sameAccount of [true, false]) {
  test(`workspace reload restores drafts and filters only for the same account (${sameAccount})`, async t => {
    const { vm, auth, storage, requests, location, navigate, mount, close } = scopedPage(t)
    await flush()
    vm.selectView('upcoming')
    vm.openEditor(task)
    vm.draft.title = 'Unsaved title'
    vm.updateDue('2026-12-06')
    navigate()
    assert.equal(location.reload.mock.callCount(), 1)
    assert.equal(location.href, '/app/weknora/platform/todos?todoId=todo#reminder')
    close()
    storage.set('weknora_selected_tenant_id', '8')
    auth.effectiveTenantId = 8
    if (!sameAccount) {
      storage.set('weknora_user', '{"id":"other"}')
      auth.currentUserId = 'other'
    }
    const reopened = mount()
    await flush()
    assert.equal(reopened.vm.editorVisible, sameAccount)
    assert.equal(reopened.vm.draft.title, sameAccount ? 'Unsaved title' : '')
    assert.equal(reopened.vm.view, sameAccount ? 'upcoming' : 'inbox')
    if (sameAccount) {
      assert.equal(reopened.vm.linkedTodo.id, task.id)
      assert.equal(reopened.vm.reminderClearedByDue, true)
      reopened.vm.save()
      await flush()
      const update = requests().find(call => call.method === 'patch')
      assert.equal(update?.headers.get('X-Tenant-ID'), '8')
      assert.equal(JSON.parse(update?.data).revision, task.revision)
    }
    reopened.close()
    assert.equal(mount().vm.editorVisible, false)
    location.pathname = '/app/weknora/platform/knowledge-bases/old-kb'
    navigate()
    assert.equal(location.href, '/app/weknora/platform/knowledge-bases')
  })
}
