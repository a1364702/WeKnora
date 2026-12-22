export type SettingsRoleKey = 'viewer' | 'contributor' | 'admin' | 'owner'

/**
 * Workspace-scoped settings access policy.
 *
 * Keep this as the single frontend source of truth for both the complete
 * Settings navigation and any shortcuts that lead into it. Backend route
 * guards remain authoritative.
 */
export const SETTINGS_SECTION_MIN_ROLE: Record<string, SettingsRoleKey> = {
  general: 'viewer',
  ollama: 'admin',
  weknoracloud: 'admin',
  models: 'viewer',
  websearch: 'admin',
  chathistory: 'admin',
  vectorstore: 'admin',
  parser: 'admin',
  storage: 'admin',
  sandbox: 'admin',
  // Install writes a root shell into the sandbox image every session of
  // that config boots. Same Admin+ bar as the sandbox editor itself.
  skills: 'admin',
  mcp: 'admin',
  system: 'viewer',
  userprofile: 'viewer',
  browserconnection: 'viewer',
  tenant: 'viewer',
  members: 'viewer',
  mymemory: 'viewer',
  memory: 'admin',
  // Members read which model each feature falls back to; editing is Admin+ inside.
  defaults: 'viewer',
  // Everyone sets their own preferences; the workspace part is Admin+ inside.
  assistant: 'viewer',
  todos: 'viewer',
  // Every member fills in their own environment variables; the workspace-wide
  // values stay on the Admin+ skills page.
  envvars: 'viewer',
}

/**
 * A management-labelled avatar shortcut has a stricter threshold than the
 * corresponding read-only Settings page.
 */
export const SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE = {
  members: 'owner',
  models: 'admin',
} as const satisfies Record<string, SettingsRoleKey>

export const SYSTEM_ADMIN_SETTINGS_SECTIONS = new Set([
  'system-global',
  'model-catalog',
  'runtime-queues',
  'platform-api-keys',
  'system-audit-log',
])

export interface SettingsAccess {
  canAccessAllTenants: boolean
  isSystemAdmin?: boolean
  hasRole: (role: SettingsRoleKey) => boolean
}

/** 系统管理和租户管理各自授权。页面可读不代表能使用管理入口。 */
export function canViewSettings(access: SettingsAccess, section: string): boolean {
  if (SYSTEM_ADMIN_SETTINGS_SECTIONS.has(section)) return access.isSystemAdmin === true
  return access.canAccessAllTenants
    || access.hasRole(SETTINGS_SECTION_MIN_ROLE[section] ?? 'viewer')
}

export function canManageSettings(
  access: SettingsAccess,
  section: keyof typeof SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE,
): boolean {
  return access.canAccessAllTenants
    || (section === 'models' && access.isSystemAdmin === true)
    || access.hasRole(SETTINGS_MANAGEMENT_SHORTCUT_MIN_ROLE[section])
}
