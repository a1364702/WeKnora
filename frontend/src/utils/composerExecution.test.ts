import assert from 'node:assert/strict'
import test from 'node:test'
import { localProjectTask, cloudComputerConfig } from './composerExecution.ts'
import { desktopFolderProjectPicker } from './desktopFolderProject.ts'
import type { SandboxConfigRecord } from '../api/system/index.ts'

test('list and read tasks require a selected device and a safe relative path', () => {
  assert.deepEqual(localProjectTask('list', '', 'device'), { operation: 'list', path: '.', device_id: 'device' })
  assert.deepEqual(localProjectTask('read', ' notes/plan.txt ', 'device'), {
    operation: 'read', path: 'notes/plan.txt', device_id: 'device',
  })
  assert.equal(localProjectTask('list', '', ''), undefined)
  for (const path of ['', '.', '/notes', '../notes', 'notes/../plan', 'C:/plan', 'notes\\plan', 'notes//plan']) {
    assert.equal(localProjectTask('read', path, 'device'), undefined, path)
  }
})

test('cloud desktop only accepts an assigned remote config with a desktop', () => {
  const configs = [
    { id: 'remote', sandbox_type: 'cube', config: { desktop_enabled: true } },
    { id: 'terminal', sandbox_type: 'e2b', config: { desktop_enabled: false } },
    { id: 'docker', sandbox_type: 'docker', config: { desktop_enabled: true } },
  ] as SandboxConfigRecord[]
  assert.equal(cloudComputerConfig(configs, 'remote')?.id, 'remote')
  for (const id of [undefined, 'terminal', 'docker', 'unknown']) assert.equal(cloudComputerConfig(configs, id), undefined)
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
