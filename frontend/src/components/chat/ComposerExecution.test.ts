import assert from 'node:assert/strict'
import test from 'node:test'
import { reactive } from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import * as execution from '../../utils/composerExecution.ts'
import type { LocalProjectTask } from '../../api/local-projects.ts'

test('local composer preselects the online bound device and submits only on that device', async context => {
  const auth = reactive({ user: { id: 'owner' }, effectiveTenantId: 7, isLiteMode: false, hasRole: () => true })
  const submitted: LocalProjectTask[] = []
  const { component } = fixture(context)
  const blocked = component(new URL('./ComposerExecution.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': {
      listDesktopDevices: async (scope: any) => {
        assert.equal(scope.expectedUserId, auth.user.id)
        assert.equal(scope.expectedTenantId, 7)
        return { data: [
          { id: 'bound', online: true }, { id: 'another', online: true },
          { id: 'offline', online: false }, { id: 'revoked', online: true, revoked_at: 'time' },
        ] }
      },
    },
    '@/api/local-projects': {
      getLocalProjectBinding: async () => ({ data: { device_id: 'bound', online: true } }),
    },
  }, {
    modelValue: 'local', projectId: 'project', deviceId: 'another',
    submitLocalTask: async (task: LocalProjectTask) => { submitted.push(task); return true },
  })
  await flush()
  assert.deepEqual(blocked.vm.devices.map((device: any) => device.id), ['bound', 'another'])
  await blocked.vm.submit()
  assert.equal(submitted.length, 0)

  const { vm } = component(new URL('./ComposerExecution.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': { listDesktopDevices: async () => ({ data: [{ id: 'bound', online: true }] }) },
    '@/api/local-projects': { getLocalProjectBinding: async () => ({ data: { device_id: 'bound', online: true } }) },
  }, {
    modelValue: 'local', projectId: 'project',
    submitLocalTask: async (task: LocalProjectTask) => { submitted.push(task); return true },
  })
  await flush()
  assert.equal(vm.selectedDeviceId, 'bound')
  await vm.submit()
  assert.deepEqual(submitted, [{ operation: 'list', path: '.', device_id: 'bound' }])
})

test('changing accounts drops in-flight local device data', async context => {
  const auth = reactive({ user: { id: 'owner' }, effectiveTenantId: 7, isLiteMode: false, hasRole: () => true })
  const requests: Array<{ signal: AbortSignal; finish: (response: unknown) => void }> = []
  const { vm } = fixture(context).component(new URL('./ComposerExecution.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': { listDesktopDevices: ({ signal }: { signal: AbortSignal }) => new Promise(finish => requests.push({ signal, finish })) },
    '@/api/local-projects': {},
  }, { modelValue: 'local', submitLocalTask: async () => true })
  auth.user.id = 'next-owner'
  assert.equal(requests[0].signal.aborted, true)
  requests[1].finish({ data: [] })
  requests[0].finish({ data: [{ id: 'old-device', online: true }] })
  await flush()
  assert.equal(vm.devices.length, 0)
})

test('opening the web menu from chat loads online computers and selects one directly', async context => {
  const auth = reactive({ user: { id: 'owner' }, effectiveTenantId: 7, isLiteMode: false, hasRole: () => true })
  const changes: Array<[string, string]> = []
  let requests = 0
  const { vm } = fixture(context).component(new URL('./ComposerExecution.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': { listDesktopDevices: async () => {
      requests++
      return { data: [{ id: 'active', name: 'DESKTOP-9DL5C31', online: true }, { id: 'inactive', online: false }] }
    } },
    '@/api/local-projects': {},
  }, {
    modelValue: 'ordinary', projectId: 'project', submitLocalTask: async () => true,
    onTargetChange: (mode: string, id: string) => changes.push([mode, id]),
  })
  assert.equal(requests, 0)
  vm.open = true
  await flush()
  assert.equal(requests, 1)
  assert.deepEqual(vm.devices.map((device: any) => device.name), ['DESKTOP-9DL5C31'])
  vm.chooseTarget('local', 'inactive')
  assert.deepEqual(changes, [])
  vm.chooseTarget('local', 'active')
  assert.deepEqual(changes, [['local', 'active']])
  assert.equal(vm.open, false)
})

test('desktop uses only this computer and never fetches the account device list', async context => {
  const auth = reactive({ user: { id: 'owner' }, effectiveTenantId: 7, isLiteMode: false, hasRole: () => true })
  const submitted: LocalProjectTask[] = []
  let currentId = 'this-computer'
  let boundId = 'other-computer'
  let bindingCalls = 0
  let listCalls = 0
  const { vm } = fixture(context).component(new URL('./ComposerExecution.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': {
      desktopCloudConfig: () => ({ localFiles: true }),
      desktopDeviceBridge: () => ({ GetCloudDeviceStatus: async (user: string, tenant: string) => {
        assert.equal(user, 'owner')
        assert.equal(tenant, '7')
        return { id: currentId, status: currentId ? 'online' : 'unavailable' }
      } }),
    },
    '@/api/devices': { listDesktopDevices: async () => { listCalls++; return { data: [] } } },
    '@/api/local-projects': { getLocalProjectBinding: async () => {
      bindingCalls++
      return { data: { device_id: boundId, online: true } }
    } },
  }, {
    modelValue: 'local', projectId: 'project',
    submitLocalTask: async (task: LocalProjectTask) => { submitted.push(task); return true },
  })
  await flush()
  assert.equal(vm.isDesktop, true)
  assert.equal(vm.targetDeviceId, 'this-computer')
  await vm.submit()
  assert.equal(submitted.length, 0)

  boundId = currentId
  await vm.refresh()
  await vm.submit()
  assert.deepEqual(submitted, [{ operation: 'list', path: '.', device_id: 'this-computer' }])

  currentId = ''
  await vm.refresh()
  assert.equal(vm.targetDeviceId, '')
  assert.equal(vm.thisDeviceStatus, 'unavailable')
  assert.equal(vm.canSubmit, false)
  assert.equal(bindingCalls, 2)
  assert.equal(listCalls, 0)
})
