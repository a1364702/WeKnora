import assert from 'node:assert/strict'
import test from 'node:test'
import { supportsRemoteSandboxDesktop } from './composerExecution.ts'
import { desktopFolderProjectPicker } from './desktopFolderProject.ts'
import type { SandboxConfigRecord } from '../api/system/index.ts'

test('sandbox desktop viewer only accepts remote configs with a desktop enabled', () => {
  const configs = [
    { id: 'remote', sandbox_type: 'cube', config: { desktop_enabled: true } },
    { id: 'terminal', sandbox_type: 'e2b', config: { desktop_enabled: false } },
    { id: 'docker', sandbox_type: 'docker', config: { desktop_enabled: true } },
  ] as SandboxConfigRecord[]
  assert.deepEqual(configs.map(supportsRemoteSandboxDesktop), [true, false, false])
})

test('folder picker is absent outside the desktop cloud runtime', async () => {
  const desktop = { project_id: 'project', device_id: 'device', name: 'Folder' }
  const go = { main: { CloudApp: { CreateDesktopFolderProject: async () => desktop } } }
  const capability = { localFiles: true }
  assert.equal(desktopFolderProjectPicker({ go }), undefined)
  assert.equal(desktopFolderProjectPicker({ __WEKNORA_DESKTOP_CLOUD__: capability }), undefined)
  assert.equal(desktopFolderProjectPicker({ __WEKNORA_DESKTOP_CLOUD__: { localFiles: false }, go }), undefined)
  assert.deepEqual(await desktopFolderProjectPicker({ __WEKNORA_DESKTOP_CLOUD__: capability, go })?.(), desktop)
})
