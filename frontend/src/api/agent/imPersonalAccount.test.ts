import assert from 'node:assert/strict'
import test from 'node:test'
import { createServer } from 'vite'

test('personal account requests use the channel endpoint and forward cancellation', async (context) => {
  const mockId = '\0mock:request'
  const server = await createServer({
    configFile: false,
    plugins: [{
      name: 'im-personal-account-transport-test',
      resolveId: (id) => id === '@/utils/request' || id === mockId ? mockId : undefined,
      load: (id) => id === mockId ? `
        export const calls = []
        export async function get(url, config) {
          calls.push(['GET', url, config.signal])
          return { data: { linked: true } }
        }
        export async function post(url, body, config) {
          calls.push(['POST', url, config.signal, body])
          return { data: { code: 'example', expires_at: '2026-12-05T03:00:00Z' } }
        }
        export async function del(url, body, config) {
          calls.push(['DELETE', url, config.signal, body])
        }
      ` : undefined,
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  context.after(() => server.close())

  const api: typeof import('./imPersonalAccount') = await server.ssrLoadModule('/src/api/agent/imPersonalAccount.ts') as typeof import('./imPersonalAccount')
  const { calls } = await server.ssrLoadModule(mockId)
  const channelId = 'test/channel'
  const { signal } = new AbortController()
  const base = '/api/v1/im-channels/test%2Fchannel/personal-account'

  assert.equal(await api.getIMPersonalAccount(channelId, signal), true)
  assert.deepEqual(await api.issueIMPairingCode(channelId, signal), { code: 'example', expires_at: '2026-12-05T03:00:00Z' })
  await api.unlinkIMPersonalAccount(channelId, signal)
  assert.deepEqual(calls, [
    ['GET', base, signal],
    ['POST', `${base}/pairing-code`, signal, {}],
    ['DELETE', base, signal, undefined],
  ])
})
