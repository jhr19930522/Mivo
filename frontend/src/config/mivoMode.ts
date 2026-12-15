/**
 * Mivo workbench-only mode feature gating.
 *
 * Keeps out-of-scope WeKnora surfaces (Agents, Auto-Wiki/Graph, Automations,
 * Sandbox/Artifacts, Toolbox, and Assistant) gated without deleting upstream
 * packages, while allowing Chat for Regulatory Review Mode.
 *
 * Enabled by default in Mivo (`VITE_MIVO_WORKBENCH_ONLY` !== 'false').
 */

export const WORKBENCH_LANDING_PATH = '/platform/knowledge-bases'

export const WORKBENCH_HIDDEN_MENU_PATHS = new Set<string>([
  'artifacts',
  'agents',
  'automations',
  'toolbox',
])

export const WORKBENCH_HIDDEN_ROUTE_NAMES = new Set<string>([
  'agentList',
  'automationList',
  'artifactLibrary',
  'toolbox',
])

export const WORKBENCH_HIDDEN_PATH_PREFIXES = [
  '/platform/agents',
  '/platform/automations',
  '/platform/artifacts',
  '/platform/toolbox',
] as const

export const WORKBENCH_HIDDEN_KB_TABS = new Set<string>(['wiki', 'graph'])

export const WORKBENCH_HIDDEN_COMMANDS = new Set<string>([
  'open-assistant',
  'open-agents',
])

export const WORKBENCH_HIDDEN_SETTINGS_SECTIONS = new Set<string>([
  'weknoracloud',
  'assistant',
  'sandbox',
  'envvars',
  'credentialvault',
  'tenant',
  'members',
  'integration-im',
  'integration-embed',
  'integration-api',
  'integration-mcpserver',
  'integration-cli',
  'integration-chrome',
  'integration-claw',
])

export const WORKBENCH_HIDDEN_BUILTIN_AGENT_IDS = new Set<string>([
  'builtin-data-analyst',
  'builtin-wiki-researcher',
  'builtin-wiki-fixer',
  'builtin-skill-installer',
  'builtin-weknora-assistant',
])

function readWorkbenchEnv(env?: Record<string, unknown>): unknown {
  if (env) return env.VITE_MIVO_WORKBENCH_ONLY
  if (typeof import.meta !== 'undefined' && (import.meta as any).env) {
    return (import.meta as any).env.VITE_MIVO_WORKBENCH_ONLY
  }
  return undefined
}

export function isWorkbenchOnlyMode(env?: Record<string, unknown>): boolean {
  const raw = readWorkbenchEnv(env)
  if (raw === false) return false
  if (typeof raw === 'string') {
    const normalized = raw.trim().toLowerCase()
    if (normalized === 'false' || normalized === '0') return false
  }
  return true
}

export function isWorkbenchHiddenMenuPath(
  path: string,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly) return false
  return WORKBENCH_HIDDEN_MENU_PATHS.has(path)
}

export function isWorkbenchHiddenCommand(
  commandId: string,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly) return false
  return WORKBENCH_HIDDEN_COMMANDS.has(commandId)
}

export function isWorkbenchHiddenKbTab(
  tab: unknown,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly || typeof tab !== 'string') return false
  return WORKBENCH_HIDDEN_KB_TABS.has(tab)
}

export function isWorkbenchHiddenSettingsSection(
  section: unknown,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly || typeof section !== 'string') return false
  return WORKBENCH_HIDDEN_SETTINGS_SECTIONS.has(section)
}

export function isWorkbenchHiddenBuiltinAgent(
  agentId: unknown,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly || typeof agentId !== 'string') return false
  return WORKBENCH_HIDDEN_BUILTIN_AGENT_IDS.has(agentId)
}

export function isWorkbenchHiddenWeKnoraCloud(
  id: unknown,
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly || typeof id !== 'string') return false
  return id === 'weknoracloud'
}

function matchesHiddenPath(path: string): boolean {
  const cleanPath = path.split('?')[0].split('#')[0]
  return WORKBENCH_HIDDEN_PATH_PREFIXES.some(
    (prefix) => cleanPath === prefix || cleanPath.startsWith(`${prefix}/`),
  )
}

export function isWorkbenchHiddenRoute(
  target: { name?: unknown; path?: string },
  workbenchOnly = isWorkbenchOnlyMode(),
): boolean {
  if (!workbenchOnly) return false
  if (typeof target.name === 'string' && WORKBENCH_HIDDEN_ROUTE_NAMES.has(target.name)) {
    return true
  }
  if (typeof target.path === 'string' && matchesHiddenPath(target.path)) {
    return true
  }
  return false
}

export function resolveWorkbenchRouteRedirect(
  target: { name?: unknown; path?: string; query?: Record<string, unknown> },
  workbenchOnly = isWorkbenchOnlyMode(),
): string | { path: string; query: Record<string, unknown>; replace: true } | null {
  if (!workbenchOnly) return null
  if (isWorkbenchHiddenRoute(target, true)) {
    return WORKBENCH_LANDING_PATH
  }
  if (
    typeof target.path === 'string' &&
    target.path.startsWith('/platform/knowledge-bases/') &&
    isWorkbenchHiddenKbTab(target.query?.tab, true)
  ) {
    const nextQuery: Record<string, unknown> = { ...(target.query || {}) }
    delete nextQuery.tab
    return {
      path: target.path,
      query: nextQuery,
      replace: true,
    }
  }
  return null
}
