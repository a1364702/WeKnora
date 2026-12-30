import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as sorting from '../../utils/resourceSorting.ts'
import { isRequestCanceled } from '../../utils/requestContext'
import { makeSteerClientId } from '../../utils/steerId'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'

function setup(t: TestContext, initialScope = 'all') {
  const f = fixture(t)
  const fetchAgentsForList = t.mock.fn(async (_params: unknown, _force: boolean) => ({
    data: [{ id: 'agent', name: 'Updated agent' }], disabled_own_agent_ids: [],
  }))
  const listOrganizationSharedAgents = t.mock.fn(async (_orgId: string) => ({
    success: true, data: [{ agent: { id: 'shared-agent' } }],
  }))
  const push = t.mock.fn(async (_to: any) => {})
  const router = { currentRoute: vue.shallowRef({ query: {} }), push }
  const createSessions = t.mock.fn(async (_data: any) => ({ data: { id: 'new' } }))
  const deps = {
    'vue-router': { useRoute: () => router.currentRoute.value, useRouter: () => router },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { error() {} } },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true, workspaceContext: { signal: new AbortController().signal } }) },
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/stores/organization': { useOrganizationStore: () => ({
      sharedAgents: [], async fetchOrganizations() {}, async fetchSharedAgents() {},
    }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({ fetchAgentsForList }) },
    '@/stores/settings': { useSettingsStore: () => ({ selectAgent() {} }) },
    '@/stores/menu': { useMenuStore: () => ({ changeIsFirstSession() {} }) },
    '@/components/sessionMutations': { notifySessionMutation() {} },
    '@/utils/steerId': { makeSteerClientId },
    '@/utils/requestContext': { isRequestCanceled },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => ({}) },
    '@/composables/useTenantModelReadiness': { useTenantModelReadiness: () => ({ loaded: vue.ref(true), isReadyForAgent: vue.ref(true) }) },
    '@/composables/useListUrlState': { useListUrlState: () => ({ scope: vue.ref(initialScope), creator: vue.ref('all'), query: vue.ref('') }) },
    '@/composables/useResourcePins': { useResourcePins: () => ({ favorites: vue.ref([]), recents: vue.ref([]) }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/stores/assistant': { useAssistantStore: () => ({ pageAccess: true }) },
    '@/api/agent': {}, '@/api/chat/index': { createSessions }, '@/api/organization': { listOrganizationSharedAgents },
    '@/config/contextualGuides': { markContextualGuideDone() {} }, '@/config/settingsRoute': {},
    '@/utils/resourceListSearch': {}, '@/utils/card-list-badge': {}, '@/utils/resourceSorting': sorting,
  }
  const page = f.component(new URL('./AgentList.vue', import.meta.url), {
    ...deps,
    '@/composables/useWebSessionCreate': f.evaluate(readFileSync(new URL('../../composables/useWebSessionCreate.ts', import.meta.url), 'utf8'), { vue, ...deps }),
  })
  return { ...f, ...page, fetchAgentsForList, listOrganizationSharedAgents, createSessions, push }
}

test('共享智能体只创建普通网页会话，重试复用请求号，切换来源后旧回执不能抢走导航', async t => {
  const f = setup(t)
  const use = (source: number) => f.vm.handleUseSharedAgentInChat({ agent: { id: 'shared' }, source_tenant_id: source })
  f.createSessions.mock.mockImplementationOnce(async () => { throw new Error('timeout') })
  await use(7)
  let release!: () => void
  f.createSessions.mock.mockImplementationOnce(() => new Promise(resolve => {
    release = () => resolve({ data: { id: 'old' } })
  }))
  const old = use(7)
  await use(7)
  await use(8)
  release()
  await old

  const requests = f.createSessions.mock.calls.map(call => call.arguments[0])
  assert.equal(requests.length, 3)
  assert.deepEqual(Object.keys(requests[0]), ['client_request_id'])
  assert.ok(requests[0].client_request_id)
  assert.equal(requests[0].client_request_id, requests[1].client_request_id)
  assert.notEqual(requests[0].client_request_id, requests[2].client_request_id)
  assert.equal(f.push.mock.callCount(), 1)
  const target = f.push.mock.calls[0].arguments[0]
  assert.equal(target.path, '/platform/chat/new')
  assert.equal(target.query.source_tenant_id, '8')
  assert.equal(target.query.agent_id, 'shared')
})

test('reserved scopes do not request organization agents on mount or selection changes', async t => {
  for (const scope of ['all', 'mine', 'shared', 'favorites', 'recents', '']) {
    await t.test(scope || 'empty', async t => {
      const f = setup(t, scope)
      await flush()
      assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 0)
      for (const selection of ['all', 'favorites', 'recents', 'shared', 'mine', '']) {
        f.vm.spaceSelection = selection
        await flush()
        assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 0)
      }
    })
  }
})

test('organization scopes still load agents and clear them when switching to recents', async t => {
  const f = setup(t, 'organization-one')
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 1)
  assert.equal(f.listOrganizationSharedAgents.mock.calls[0].arguments[0], 'organization-one')
  assert.equal(f.vm.spaceAgentsList.length, 1)

  f.vm.spaceSelection = 'recents'
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 1)
  assert.equal(f.vm.spaceAgentsList.length, 0)

  f.vm.spaceSelection = 'organization-two'
  await flush()
  assert.equal(f.listOrganizationSharedAgents.mock.callCount(), 2)
  assert.equal(f.listOrganizationSharedAgents.mock.calls[1].arguments[0], 'organization-two')
  assert.equal(f.vm.spaceAgentsList.length, 1)
})

test('refreshes the mounted agent list once per burst, ignoring other areas and unmounted pages', async t => {
  const f = setup(t)
  await flush()
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
  f.fetchAgentsForList.mock.resetCalls()
  f.emit(change('knowledge.update'))
  t.mock.timers.tick(300)
  assert.equal(f.fetchAgentsForList.mock.callCount(), 0)
  f.emit(change('agent.create'))
  f.emit(change('agent.delete'))
  t.mock.timers.tick(300)
  await flush()
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
  assert.equal(f.fetchAgentsForList.mock.calls[0].arguments[1], true)
  assert.equal(f.vm.agents[0].name, 'Updated agent')
  f.close()
  f.emit(change('agent.update'))
  t.mock.timers.tick(300)
  assert.equal(f.fetchAgentsForList.mock.callCount(), 1)
})

test('the assistant create entry opens its own dialog instead of the editor', async t => {
  const f = setup(t)
  await flush()
  assert.equal(f.vm.assistantCreateVisible, false)
  f.vm.assistantCreateVisible = true
  assert.equal(f.vm.assistantCreateVisible, true)
  assert.equal(f.vm.editorVisible, false)
})

test('the original create entry opens the configuration form directly', async t => {
  const f = setup(t)
  await flush()
  f.vm.editingAgent = { id: 'previous-agent' }
  f.vm.editorMode = 'edit'
  f.vm.editorInitialSection = 'knowledge'
  f.vm.handleCreateAgent()
  assert.equal(f.vm.editorVisible, true)
  assert.equal(f.vm.editorMode, 'create')
  assert.equal(f.vm.editorInitialSection, 'basic')
  assert.equal(f.vm.editingAgent, null)
})
