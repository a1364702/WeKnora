import assert from 'node:assert/strict'
import test from 'node:test'
import { reactive } from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import * as execution from '../../utils/composerExecution.ts'

const composer = new URL('./ComposerExecution.vue', import.meta.url)
const device = (id: string, kind: 'local' | 'cloud', ready = true) => ({
  id, name: id, execution_kind: kind, execution_online: ready, online: true,
})
const account = () => reactive({ user: { id: 'owner' }, effectiveTenantId: 7, isLiteMode: false, hasRole: () => true })
const translations = { useI18n: () => ({ t: (key: string) => key }) }

test('web picker distinguishes Windows and cloud workers and reports an offline selection', async context => {
  const changes: string[][] = []
  const { vm } = fixture(context).component(composer, {
    'vue-i18n': translations,
    '@/stores/auth': { useAuthStore: account },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': { listDesktopDevices: async (scope: any) => {
      assert.equal(scope.expectedUserId, 'owner')
      assert.equal(scope.expectedTenantId, 7)
      return { data: [device('windows', 'local', false), device('cloud', 'cloud'),
        { ...device('revoked', 'local'), revoked_at: 'now' }, { id: 'file-only', online: true }] }
    } },
  }, { modelValue: 'local', deviceId: 'windows', onTargetChange: (...choice: string[]) => changes.push(choice) })
  await flush()
  assert.deepEqual(vm.devices.map((item: any) => item.id), ['windows', 'cloud'])
  assert.equal(vm.selectedError, 'projects.execution.deviceOffline')
  vm.chooseTarget('local', 'cloud')
  vm.chooseTarget('cloud', 'cloud')
  vm.chooseTarget('ordinary')
  assert.deepEqual(changes, [['cloud', 'cloud'], ['ordinary', '']])
})

test('Wails local choice stays on this computer and cloud remains selectable', async context => {
  const changes: string[][] = []
  const { vm } = fixture(context).component(composer, {
    'vue-i18n': translations,
    '@/stores/auth': { useAuthStore: account },
    '@/utils/composerExecution': { ...execution, resolveCurrentExecutionDevice: async () => ({ ok: true, id: 'this-computer' }) },
    '@/utils/desktop-cloud': { desktopCloudConfig: () => ({ localFiles: true }) },
    '@/api/devices': { listDesktopDevices: async () => ({ data: [
      device('this-computer', 'local', false), device('other-computer', 'local'), device('cloud', 'cloud'),
    ] }) },
  }, { modelValue: 'local', deviceId: 'other-computer', onTargetChange: (...choice: string[]) => changes.push(choice) })
  await flush()
  assert.deepEqual(vm.devices.map((item: any) => item.id), ['cloud'])
  assert.equal(vm.selectedError, 'projects.execution.deviceOffline')
  vm.chooseTarget('local', 'other-computer')
  vm.chooseTarget('local')
  vm.chooseTarget('cloud', 'cloud')
  assert.deepEqual(changes, [['local', ''], ['cloud', 'cloud']])
})

test('changing accounts drops in-flight device data', async context => {
  const auth = account()
  const requests: Array<{ signal: AbortSignal; finish: (response: unknown) => void }> = []
  const { vm } = fixture(context).component(composer, {
    'vue-i18n': translations,
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/composerExecution': execution,
    '@/utils/desktop-cloud': { desktopCloudConfig: () => undefined },
    '@/api/devices': { listDesktopDevices: ({ signal }: { signal: AbortSignal }) => new Promise(finish => requests.push({ signal, finish })) },
  }, { modelValue: 'cloud', deviceId: 'old-device' })
  auth.user.id = 'next-owner'
  assert.equal(requests[0].signal.aborted, true)
  requests[1].finish({ data: [] })
  requests[0].finish({ data: [device('old-device', 'cloud')] })
  await flush()
  assert.equal(vm.devices.length, 0)
  assert.equal(vm.selectedError, 'projects.execution.deviceMissing')
})
