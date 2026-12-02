/**
 * Pure helpers generating copy-ready MCP JSON configuration snippets for
 * Mivo's unified built-in Go MCP Server (`/mcp`) authenticated via a Member's
 * personal API Key (`Authorization: Bearer <api-key>`).
 *
 * Kept free of Vue / Vite-only globals so it can be unit-tested directly with
 * Node `tsx --test`.
 */

export const MIVO_MCP_API_KEY_PLACEHOLDER = '<your-api-key>'
export const MIVO_MCP_SERVER_KEY = 'mivo'

export const MIVO_MCP_PHASE1_TOOLS = [
  'list_spaces',
  'search_knowledge',
  'grep_chunks',
  'list_documents',
  'read_document',
] as const

export type MivoMcpAgentId = 'antigravity' | 'codex' | 'workbuddy' | 'deepseekHarness'

export interface MivoMcpAgentPreset {
  id: MivoMcpAgentId
  label: string
  configPathHint: string
  snippet: string
}

/**
 * Resolve Mivo's live unified `/mcp` URL from an explicit origin/base URL (or
 * `window.location.origin` when called in a browser). Strips trailing slashes
 * and any `/api/v1` API prefix before appending `/mcp`.
 */
export function buildMivoMcpUrl(originOrBaseUrl?: string): string {
  let raw = (originOrBaseUrl ?? '').trim()
  if (!raw && typeof window !== 'undefined') {
    const runtimeBase = (
      window as Window & { __RUNTIME_CONFIG__?: { MCP_BASE_URL?: string } }
    ).__RUNTIME_CONFIG__?.MCP_BASE_URL?.trim()
    if (runtimeBase) {
      raw = runtimeBase
    } else if (window.location?.origin && window.location.origin !== 'null') {
      raw = window.location.origin
    }
  }
  if (!raw || raw === 'null') {
    return '/mcp'
  }
  const normalized = raw.replace(/\/+$/, '').replace(/\/api\/v1$/i, '')
  if (!normalized) {
    return '/mcp'
  }
  return `${normalized}/mcp`
}

function bearerHeaderValue(apiKey?: string): string {
  const trimmed = (apiKey ?? '').trim()
  return `Bearer ${trimmed || MIVO_MCP_API_KEY_PLACEHOLDER}`
}

function formatJson(value: unknown): string {
  return JSON.stringify(value, null, 2)
}

/**
 * Build copy-ready MCP JSON configuration snippets for Antigravity, Codex,
 * WorkBuddy, and DeepSeek Harness pointing at Mivo's unified `/mcp` endpoint.
 * When `apiKey` is provided (e.g. immediately after creating a key in the same
 * session), it is pre-filled into the `Authorization` header; otherwise the
 * clearly visible `<your-api-key>` placeholder is used.
 */
export function buildMivoMcpAgentPresets(mcpUrl: string, apiKey = ''): MivoMcpAgentPreset[] {
  const url = (mcpUrl || '').trim() || '/mcp'
  const authorization = bearerHeaderValue(apiKey)

  return [
    {
      id: 'antigravity',
      label: 'Antigravity',
      configPathHint: 'mcp_config.json',
      snippet: formatJson({
        mcpServers: {
          [MIVO_MCP_SERVER_KEY]: {
            serverUrl: url,
            headers: {
              Authorization: authorization,
            },
          },
        },
      }),
    },
    {
      id: 'codex',
      label: 'Codex',
      configPathHint: '~/.codex/config.json',
      snippet: formatJson({
        mcpServers: {
          [MIVO_MCP_SERVER_KEY]: {
            type: 'http',
            url,
            headers: {
              Authorization: authorization,
            },
          },
        },
      }),
    },
    {
      id: 'workbuddy',
      label: 'WorkBuddy',
      configPathHint: 'mcp.json',
      snippet: formatJson({
        mcpServers: {
          [MIVO_MCP_SERVER_KEY]: {
            transport: 'streamable-http',
            url,
            headers: {
              Authorization: authorization,
            },
          },
        },
      }),
    },
    {
      id: 'deepseekHarness',
      label: 'DeepSeek Harness',
      configPathHint: 'mcp_servers.json',
      snippet: formatJson({
        mcpServers: {
          [MIVO_MCP_SERVER_KEY]: {
            transport: 'http',
            url,
            headers: {
              Authorization: authorization,
            },
          },
        },
      }),
    },
  ]
}
