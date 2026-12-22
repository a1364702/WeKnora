import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import axios, { type InternalAxiosRequestConfig } from 'axios'
import { fixture } from '../test-utils/vueFixture'

function setup(t: TestContext) {
  const values = new Map([
    ['weknora_user', '{"id":"alice"}'],
    ['weknora_token', 'original'],
  ])
  const f = fixture(t, {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => {
      values.set(key, value)
    },
    removeItem: key => {
      values.delete(key)
    },
  })
  const context = f.evaluate(
    readFileSync(new URL('./requestContext.ts', import.meta.url), 'utf8'),
    {},
  ) as typeof import('./requestContext')
  const workspace = context.setRequestIdentity('alice', 7)!

  const calls: InternalAxiosRequestConfig[] = []
  const hooks = {
    respond: async (_config: InternalAxiosRequestConfig) => {},
    refresh: async () => {
      values.set('weknora_token', 'renewed')
    },
  }
  const adapter = async (config: InternalAxiosRequestConfig) => {
    calls.push(config)
    await hooks.respond(config)
    return { config, status: 200, statusText: 'OK', headers: {}, data: { success: true } }
  }
  const request = f.evaluate(readFileSync(new URL('./request.ts', import.meta.url), 'utf8'), {
    axios: { create: () => axios.create({ adapter }), CanceledError: axios.CanceledError },
    './requestContext': context,
    './index': { generateRandomString: () => 'id' },
    '@/i18n': { global: { t: String } },
    './api-base': { getApiBaseUrl: () => '' },
    './uploadLimit': {},
    './requestTimeouts': { isTimeoutError: () => false },
    './authRefresh': {
      isEmbedPage: () => false,
      refreshAccessTokenShared: () => hooks.refresh(),
    },
  }) as typeof import('./request')
  return { context, workspace, values, request, hooks, calls }
}

const url = '/api/v1/sessions'

test('普通请求固定本页租户，续期只更新凭据', async t => {
  const { request, values, calls, hooks, context, workspace } = setup(t)
  hooks.respond = async config => {
    if (calls.length === 1) {
      values.set('weknora_selected_tenant_id', '8')
      throw { config, response: { status: 401 } }
    }
  }

  await request.post(url, { title: 'a' })
  assert.deepEqual(
    calls.map(c => [c.headers.Authorization, c.headers.get('X-Tenant-ID')]),
    [
      ['Bearer original', '7'],
      ['Bearer renewed', '7'],
    ],
  )
  assert.equal(context.setRequestIdentity('alice', 7), workspace)
  assert.equal(workspace.signal.aborted, false)
})

test('续期期间离开再切回同一空间，旧操作不能重发', async t => {
  const { context, request, hooks, calls, workspace } = setup(t)
  hooks.respond = async config => {
    throw { config, response: { status: 401 } }
  }
  hooks.refresh = async () => {
    context.setRequestIdentity('alice', 8)
    context.setRequestIdentity('alice', 7)
  }

  await assert.rejects(request.post(url), context.isRequestCanceled)
  assert.equal(calls.length, 1)
  assert.equal(workspace.signal.aborted, true)
})

test('其他标签页换号，旧响应和后续请求都不能沿用新账号', async t => {
  const { request, values, calls, context } = setup(t)
  const pending = request.get(url)
  values.set('weknora_user', '{"id":"bob"}')
  values.set('weknora_token', 'other')
  await assert.rejects(pending, context.isRequestCanceled)
  await assert.rejects(request.post(url), context.isRequestCanceled)
  assert.equal(calls.length, 1)
  assert.equal(context.readRequestCredentials(), undefined)
})

test('调用方取消不影响同一空间的其他请求，重新登录使旧操作失效', async t => {
  const { request, context } = setup(t)
  const controller = new AbortController()
  const first = request.get(url, { signal: controller.signal })
  const second = request.get(url)
  controller.abort()
  await assert.rejects(first, context.isRequestCanceled)
  assert.equal((await second).success, true)

  const pending = request.put(url)
  context.setRequestIdentity('', null)
  context.setRequestIdentity('alice', 7)
  await assert.rejects(pending, context.isRequestCanceled)
})

test('公开认证、嵌入请求和无空间账号分别使用自己的凭据', async t => {
  const { request, context, calls } = setup(t)
  await request.post('/api/v1/auth/login')
  await request.get('/api/v1/embed/channel/config', { headers: { Authorization: 'Embed visitor' } })
  context.setRequestIdentity('alice', null)
  await request.get('/api/v1/auth/me')
  assert.deepEqual(
    calls.map(c => [c.headers.Authorization, c.headers.get('X-Tenant-ID')]),
    [
      [undefined, undefined],
      ['Embed visitor', undefined],
      ['Bearer original', undefined],
    ],
  )
})

test('首次用令牌恢复账号时，换号后的旧结果不能覆盖新登录', async t => {
  const { request, context, values, calls } = setup(t)
  context.setRequestIdentity('', null)
  values.delete('weknora_user')
  const pending = request.get('/api/v1/auth/me')
  values.set('weknora_token', 'other')
  await assert.rejects(pending, context.isRequestCanceled)
  assert.equal(calls[0].headers.get('X-Tenant-ID'), undefined)
  await assert.rejects(request.post(url), context.isRequestCanceled)
})
