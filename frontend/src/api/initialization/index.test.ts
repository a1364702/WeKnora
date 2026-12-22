import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { fixture } from '../../test-utils/vueFixture'

test('多模态请求只使用当前身份，忽略切换空间后返回的结果', async t => {
  const calls: RequestInit[] = []
  const identity = new AbortController()
  let credentials: ReturnType<typeof import('../../utils/requestContext').readRequestCredentials>
  const f = fixture(t, undefined, {
    globals: {
      FormData,
      fetch: async (_url: string, init: RequestInit) => {
        calls.push(init)
        return Response.json({ success: true, data: { success: true } })
      },
    },
  })
  const { testMultimodalFunction } = f.evaluate(
    readFileSync(new URL('./index.ts', import.meta.url), 'utf8'),
    {
      '../../utils/request': {},
      '../../utils/api-base': { getApiBaseUrl: () => '' },
      '@/utils/requestContext': { readRequestCredentials: () => credentials },
      '@/i18n': { global: { t: String } },
    },
  ) as typeof import('./index')
  const send = () => testMultimodalFunction({
    image: new File([], 'image.png'),
    vlm_model: 'model',
    vlm_base_url: '',
    chunk_size: 100,
    chunk_overlap: 10,
    separators: [],
  })

  await assert.rejects(send(), /tokenNotFound/)
  assert.equal(calls.length, 0)

  credentials = { token: 'token', tenantId: '', signal: identity.signal }
  assert.equal((await send()).success, true)
  assert.deepEqual({ ...calls[0]!.headers }, { Authorization: 'Bearer token' })

  credentials = { ...credentials, tenantId: '7' }
  const pending = send()
  assert.deepEqual({ ...calls[1]!.headers }, { Authorization: 'Bearer token', 'X-Tenant-ID': '7' })
  assert.equal(calls[1]!.signal, identity.signal)
  identity.abort()
  await assert.rejects(pending, { name: 'AbortError' })
})
