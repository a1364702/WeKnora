import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { reactive } from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

type RequestScope = { signal: AbortSignal; expectedUserId: string; expectedTenantId?: number }
const response = (enabled: boolean) => ({ success: true, data: { receive_im_reminders: enabled } })

function settings(context: TestContext, { imAvailable = false, failFirstLoad = false } = {}) {
  const harness = fixture(context, undefined, { tags: { 't-button': 'button', 't-switch': 'im-switch' } })
  const auth = reactive({ isLoggedIn: true, currentUserId: 'user', effectiveTenantId: 7 })
  const get = context.mock.fn(async (_url: string, _scope: RequestScope): Promise<unknown> => response(auth.currentUserId === 'user'))
  if (failFirstLoad) get.mock.mockImplementationOnce(async () => { throw new Error('GET failed') })
  const patch = context.mock.fn(async (_url: string, body: { receive_im_reminders: boolean }, _scope: RequestScope): Promise<unknown> => response(body.receive_im_reminders))
  const api = harness.evaluate(readFileSync(new URL('../../api/todos.ts', import.meta.url), 'utf8'), {
    '@/utils/request': { get, patch },
  })
  const mounted = harness.component(new URL('./TodoSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: String }) },
    '@/api/todos': api,
    '@/stores/auth': { useAuthStore: () => auth },
  }, { imAvailable }, true)
  return { ...mounted, auth, get, patch, toggle: () => mounted.find(node => node.tag === 'im-switch')?.props }
}

test('the account switch loads and saves with no workspace fence or IM settings access', async context => {
  const { auth, find, get, patch, toggle } = settings(context)
  assert.equal(toggle()?.disabled, true)
  await flush()
  assert.equal(toggle()?.value, true)
  assert.equal(toggle()?.disabled, false)
  assert.equal(find(node => node.text === 'settings.todos.manageIM'), undefined)
  const [getURL, getScope] = get.mock.calls[0]!.arguments
  assert.equal(getURL, '/api/v1/todos/preferences')
  assert.equal(getScope.expectedUserId, 'user')
  assert.equal(getScope.expectedTenantId, undefined)

  auth.effectiveTenantId = 8
  const change = toggle()?.onChange as (value: boolean) => Promise<void>
  await change(false)
  await flush()
  assert.equal(get.mock.callCount(), 1)
  const [patchURL, body, patchScope] = patch.mock.calls[0]!.arguments
  assert.equal(patchURL, getURL)
  assert.equal(JSON.stringify(body), '{"receive_im_reminders":false}')
  assert.equal(patchScope.expectedUserId, 'user')
  assert.equal(patchScope.expectedTenantId, undefined)
  assert.equal(toggle()?.value, false)
})

test('a failed load can be retried and a failed save retains the confirmed setting', async context => {
  const { vm, find, patch, toggle } = settings(context, { imAvailable: true, failFirstLoad: true })
  await flush()
  assert.equal(find(node => node.text === 'settings.todos.preferenceLoadFailed')?.props.role, 'alert')
  assert.equal(toggle(), undefined)
  const retry = find(node => node.tag === 'button' && node.children.some(child => child.text === 'common.retry'))?.props.onClick as () => void
  retry()
  await flush()
  assert.equal(toggle()?.value, true)

  patch.mock.mockImplementationOnce(async () => { throw new Error('PATCH failed') })
  await vm.savePreference(false)
  await flush()
  assert.equal(toggle()?.value, true)
  assert.equal(find(node => node.text === 'common.saveFailed')?.props.role, 'alert')
})

test('switching accounts aborts pending saves and ignores late responses', async context => {
  const { vm, auth, patch, toggle, close, get } = settings(context)
  await flush()
  let finishSave!: (result: unknown) => void
  patch.mock.mockImplementationOnce(() => new Promise(resolve => { finishSave = resolve }))
  const saving = vm.savePreference(false)
  const signal = patch.mock.calls[0]!.arguments[2].signal
  await flush()
  assert.equal(toggle()?.disabled, true)

  auth.currentUserId = 'other'
  assert.equal(signal.aborted, true)
  await flush()
  assert.equal(toggle()?.value, false)
  finishSave(response(true))
  await saving
  await flush()
  assert.equal(toggle()?.value, false)
  const nextScope = get.mock.calls[1]!.arguments[1]
  assert.equal(nextScope.expectedUserId, 'other')
  close()
  assert.equal(nextScope.signal.aborted, true)
})
