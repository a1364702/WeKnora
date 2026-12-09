import assert from 'node:assert/strict'
import test from 'node:test'
import { reactive } from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import type { Project, ProjectRequestScope } from '../../api/projects.ts'

test('project history follows the selected project and discards stale responses', async (t) => {
  const auth = reactive({ user: { id: 'owner' }, effectiveTenantId: 1 })
  const route = reactive({ query: { project: 'first' } })
  const projects: Project[] = [
    { id: 'first', name: 'First', storage_mode: 'cloud' },
    { id: 'second', name: 'Second', storage_mode: 'local' },
  ]
  const requests: Array<{ id: string; scope: ProjectRequestScope; complete: (data: unknown) => void }> = []
  const { vm } = fixture(t).component(new URL('./Projects.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({}) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/desktop-cloud': { desktopDeviceBridge: () => undefined },
    '@/utils/desktopFolderProject': { desktopFolderProjectPicker: () => undefined },
    '@/utils/sessionArtifacts': { formatArtifactDateTime: () => '' },
    '@/api/projects': { listProjects: async () => ({ data: projects }) },
    '@/api/chat': {
      getSessionsList: (_page: number, _limit: number, _source: unknown, _kind: unknown, id: string, scope: ProjectRequestScope) =>
        new Promise(complete => { requests.push({ id, scope, complete }) }),
    },
  })
  await flush()
  assert.equal(requests[0].id, 'first')
  assert.equal(requests[0].scope.expectedUserId, 'owner')
  assert.equal(requests[0].scope.expectedTenantId, 1)

  route.query.project = 'second'
  await flush()
  assert.equal(requests[1].id, 'second')
  requests[1].complete({ data: [{ id: 'current' }], total: 1 })
  requests[0].complete({ data: [{ id: 'stale' }], total: 30 })
  await flush()
  assert.equal(vm.sessions[0].id, 'current')
  assert.equal(vm.total, 1)
})

test('a project list response cannot repopulate another account or space', async (t) => {
  const auth = reactive({ user: { id: 'first' }, effectiveTenantId: 1 })
  const requests: Array<(data: unknown) => void> = []
  const { vm } = fixture(t).component(new URL('./Projects.vue', import.meta.url), {
    'vue-router': { useRoute: () => ({ query: {} }), useRouter: () => ({}) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/utils/desktop-cloud': { desktopDeviceBridge: () => undefined },
    '@/utils/desktopFolderProject': { desktopFolderProjectPicker: () => undefined },
    '@/utils/sessionArtifacts': { formatArtifactDateTime: () => '' },
    '@/api/projects': { listProjects: () => new Promise(complete => { requests.push(complete) }) },
    '@/api/chat': { getSessionsList: async () => ({ data: [], total: 0 }) },
  })
  auth.user.id = 'second'
  requests[1]({ data: [] })
  requests[0]({ data: [{ id: 'private-first-project' }] })
  await flush()
  assert.equal(vm.projects.length, 0)
})

test('a linked folder can be read directly from the project page', async (context) => {
  const requested: Array<[string, string]> = []
  const { vm } = fixture(context).component(new URL('./LocalProjectFiles.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: {} },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true }) },
    '@/api/local-projects': {
      getLocalProjectBinding: async () => ({ data: { device_name: 'Desktop', online: true } }),
      listLocalProjectJobs: async () => ({ data: [] }),
      readLocalProjectFile: async (projectId: string, path: string) => { requested.push([projectId, path]) },
    },
  }, { projectId: 'first', scope: { expectedUserId: 'owner', expectedTenantId: 1 } })

  await flush()
  vm.path = ' notes.txt '
  await vm.submitRead()
  assert.deepEqual(requested, [['first', 'notes.txt']])
  assert.equal(vm.path, '')
})
