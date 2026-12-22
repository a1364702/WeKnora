import assert from 'node:assert/strict'
import test from 'node:test'

import {
  canViewSettings,
  canManageSettings,
  SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE,
  SETTINGS_SECTION_MIN_ROLE,
  SYSTEM_ADMIN_SETTINGS_SECTIONS,
} from './settingsAccess'

test('成员名册、模型管理和系统管理分别按原角色限制展示', () => {
  const viewer = {
    canAccessAllTenants: false,
    hasRole: (role: string) => role === 'viewer',
  }
  const platform = { ...viewer, isSystemAdmin: true }
  const crossTenant = { ...viewer, canAccessAllTenants: true }

  assert.equal(canViewSettings(viewer, 'members'), true)
  assert.equal(canManageSettings(viewer, 'members'), false)
  assert.equal(canManageSettings(platform, 'members'), false)
  assert.equal(canManageSettings(platform, 'models'), true)
  assert.equal(canViewSettings(platform, 'system-global'), true)
  assert.equal(canViewSettings(crossTenant, 'system-global'), false)
  assert.equal(canManageSettings(crossTenant, 'members'), true)
  assert.equal(canViewSettings(viewer, 'skills'), false)
})

test('management shortcuts are stricter than read-only settings pages', () => {
  assert.equal(SETTINGS_SECTION_MIN_ROLE.members, 'viewer')
  assert.equal(SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE.members, 'owner')
  assert.equal(SETTINGS_SECTION_MIN_ROLE.models, 'viewer')
  assert.equal(SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE.models, 'admin')
})

test('the skill catalog is admin-only like the sandbox it installs into', () => {
  assert.equal(SETTINGS_SECTION_MIN_ROLE.skills, 'admin')
  assert.equal(SETTINGS_SECTION_MIN_ROLE.skills, SETTINGS_SECTION_MIN_ROLE.sandbox)
  // Skills live in the sidebar toolbox, so the avatar menu has no shortcut.
  assert.equal(Object.prototype.hasOwnProperty.call(SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE, 'skills'), false)
})

test('personal skill environment variables are visible to every member', () => {
  assert.equal(SETTINGS_SECTION_MIN_ROLE.envvars, 'viewer')
  // Workspace-wide skill env values live on the Admin+ skills page; a
  // management shortcut on the avatar menu would only duplicate that entrance.
  assert.equal(
    Object.prototype.hasOwnProperty.call(SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE, 'envvars'),
    false,
  )
})

test('system administration settings stay explicitly system-admin-only', () => {
  assert.deepEqual(
    [...SYSTEM_ADMIN_SETTINGS_SECTIONS],
    ['system-global', 'model-catalog', 'runtime-queues', 'platform-api-keys', 'system-audit-log'],
  )
})

test('personal to-do settings are visible to every workspace member', () => {
  assert.equal(SETTINGS_SECTION_MIN_ROLE.todos, 'viewer')
})
