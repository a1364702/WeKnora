import assert from 'node:assert/strict'
import test from 'node:test'
import { ref } from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

test('the paired-device ZIP button renders and downloads the archive', async context => {
  const warn = context.mock.method(console, 'warn', () => {})
  const device = { id: 'paired', label: 'Chrome', last_seen_at: '2026-12-05T09:00:00Z' }
  const offline = { enabled: true, connected: false, device, extension_available: true }
  let connection: typeof offline & { extension_version?: string } = offline
  const archive = new Blob(['mock ZIP'])
  const getDown = context.mock.fn(async (_url: string) => archive)
  const createObjectURL = context.mock.fn((_blob: Blob) => 'blob:extension')
  const revokeObjectURL = context.mock.fn((_url: string) => {})
  const link = { href: '', download: '', click: context.mock.fn() }
  const { find } = fixture(context, undefined, {
    globals: { document: { createElement: () => link }, URL: { createObjectURL, revokeObjectURL } },
    tags: { 't-button': 'button', 't-icon': 'i', 't-skeleton': 'div', 't-popconfirm': 'div', 't-switch': 'input' },
  }).component(new URL('./BrowserConnectionSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: String, locale: ref('en-US') }) },
    '@/utils/request': { get: async () => ({ data: connection }), getDown },
    '@/utils/browserPairingOrigin': {},
    '@/stores/browserConnection': { useBrowserConnectionStore: () => ({ apply() {} }) },
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/assets/browserskill/logo.png': { default: 'logo.png' },
  }, {}, true)
  const download = () => find(node => node.tag === 'button' && String(node.props.class).includes('fallback-download'))
  const poll = async (next: typeof connection, elapsed = 5000) => {
    connection = next
    context.mock.timers.tick(elapsed)
    await flush()
  }
  await flush()
  const button = download()
  assert.ok(button)
  assert.equal(button.props.disabled, false)
  assert.ok(find(node => node.text.includes('localBrowser.downloadExtension (ZIP)'), button))
  await (button.props.onClick as () => Promise<void>)()
  assert.match(getDown.mock.calls[0]!.arguments[0], /^\/api\/v1\/me\/browser\/extension\?t=\d+$/)
  assert.equal(createObjectURL.mock.calls[0]!.arguments[0], archive)
  assert.equal(link.href, 'blob:extension')
  assert.equal(link.download, 'browser-skill-weknora.zip')
  assert.equal(link.click.mock.callCount(), 1)
  context.mock.timers.tick(1000)
  assert.equal(revokeObjectURL.mock.calls[0]!.arguments[0], 'blob:extension')

  await poll({ ...offline, connected: true, extension_version: '0.4.1' }, 4000)
  assert.ok(download())
  await poll({ ...offline, extension_available: false })
  assert.equal(download()?.props.disabled, true)
  await poll({ ...offline, connected: true, extension_version: '0.6.0' })
  assert.equal(download(), undefined)
  assert.deepEqual(warn.mock.calls.map(call => call.arguments[0]), [], '组件应能在 fixture 中无警告地渲染')
})
