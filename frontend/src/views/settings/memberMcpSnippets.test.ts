import assert from 'node:assert/strict'
import test from 'node:test'
import {
  MIVO_MCP_API_KEY_PLACEHOLDER,
  MIVO_MCP_PHASE1_TOOLS,
  MIVO_MCP_SERVER_KEY,
  buildMivoMcpAgentPresets,
  buildMivoMcpUrl,
  type MivoMcpAgentId,
} from './memberMcpSnippets.ts'

test('buildMivoMcpUrl derives the unified /mcp endpoint from origin or API base URL', () => {
  assert.equal(buildMivoMcpUrl('https://mivo.company.internal'), 'https://mivo.company.internal/mcp')
  assert.equal(buildMivoMcpUrl('https://mivo.company.internal/'), 'https://mivo.company.internal/mcp')
  assert.equal(buildMivoMcpUrl('https://mivo.company.internal/api/v1'), 'https://mivo.company.internal/mcp')
  assert.equal(buildMivoMcpUrl('https://mivo.company.internal/api/v1/'), 'https://mivo.company.internal/mcp')
  assert.equal(buildMivoMcpUrl('http://localhost:8080'), 'http://localhost:8080/mcp')
  assert.equal(buildMivoMcpUrl(''), '/mcp')
  assert.equal(buildMivoMcpUrl('null'), '/mcp')
})

test('buildMivoMcpAgentPresets generates valid copy-ready JSON for all 4 target agents with placeholder masking', () => {
  const url = 'https://mivo.company.internal/mcp'
  const presets = buildMivoMcpAgentPresets(url)

  const expectedIds: MivoMcpAgentId[] = ['antigravity', 'codex', 'workbuddy', 'deepseekHarness']
  assert.deepEqual(presets.map((p) => p.id), expectedIds)
  assert.deepEqual(presets.map((p) => p.label), ['Antigravity', 'Codex', 'WorkBuddy', 'DeepSeek Harness'])

  for (const preset of presets) {
    const parsed = JSON.parse(preset.snippet) as {
      mcpServers: Record<string, { url?: string; serverUrl?: string; headers: { Authorization: string } }>
    }
    const serverCfg = parsed.mcpServers?.[MIVO_MCP_SERVER_KEY]
    assert.ok(serverCfg, `${preset.id} must define mcpServers.${MIVO_MCP_SERVER_KEY}`)
    assert.equal(serverCfg.url || serverCfg.serverUrl, url, `${preset.id} must point to live /mcp URL`)
    assert.equal(
      serverCfg.headers.Authorization,
      `Bearer ${MIVO_MCP_API_KEY_PLACEHOLDER}`,
      `${preset.id} must mask Bearer token with placeholder when no fresh key exists`,
    )
    assert.ok(preset.configPathHint.length > 0, `${preset.id} should include a config file hint`)
  }
})

test('buildMivoMcpAgentPresets pre-fills freshly created Member API Key into every agent snippet', () => {
  const url = 'http://localhost:8080/mcp'
  const freshKey = 'mvk_live_created_token_123456'
  const presets = buildMivoMcpAgentPresets(url, freshKey)

  for (const preset of presets) {
    const parsed = JSON.parse(preset.snippet) as {
      mcpServers: Record<string, { url?: string; serverUrl?: string; headers: { Authorization: string } }>
    }
    const serverCfg = parsed.mcpServers[MIVO_MCP_SERVER_KEY]
    assert.equal(serverCfg.headers.Authorization, `Bearer ${freshKey}`)
    assert.equal(preset.snippet.includes(MIVO_MCP_API_KEY_PLACEHOLDER), false)
  }
})

test('MIVO_MCP_PHASE1_TOOLS advertises strictly the 5 Phase 1 read-only retrieval tools', () => {
  assert.deepEqual([...MIVO_MCP_PHASE1_TOOLS], [
    'list_spaces',
    'search_knowledge',
    'grep_chunks',
    'list_documents',
    'read_document',
  ])
})
