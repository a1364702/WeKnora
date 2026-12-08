import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { fixture } from '../test-utils/vueFixture.ts'

test('session job submit and history use only the scoped local-project endpoint', async context => {
  const calls: unknown[][] = []
  const api = fixture(context, undefined, { globals: { URLSearchParams } }).evaluate(readFileSync(new URL('./local-projects.ts', import.meta.url), 'utf8'), {
    '@/utils/request': {
      get: (...args: unknown[]) => calls.push(args), post: (...args: unknown[]) => calls.push(args),
    },
  })
  const scope = { expectedUserId: 'owner', expectedTenantId: 9 }
  const task = { operation: 'list', path: '.', device_id: 'device' }
  api.submitLocalProjectTask('project', 'original-session', task, scope)
  api.listLocalProjectJobs('project', scope, 'original-session')
  api.listLocalProjectJobs('project', scope)
  assert.equal(calls[0][0], '/api/v1/local-projects/project/jobs')
  assert.deepEqual({ ...calls[0][1] as object }, { ...task, session_id: 'original-session' })
  assert.equal(calls[0][2], scope)
  assert.equal(calls[1][0], '/api/v1/local-projects/project/jobs?session_id=original-session')
  assert.equal(calls[1][1], scope)
  assert.equal(calls[2][0], '/api/v1/local-projects/project/jobs')
})
