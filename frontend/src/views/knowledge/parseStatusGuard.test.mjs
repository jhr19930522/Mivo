import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

import * as canonicalStatus from '../../utils/knowledgeProcessingStatus.ts'
import * as compatIndexStatus from './documentIndexStatus.ts'

/**
 * Deterministic parse_status guard (modeled after styleGuard.test.mjs).
 *
 * Mivo uses `pending_index` and `failed_index` alongside legacy `pending` and
 * `failed` parse statuses. Comparing `parse_status` / `parseStatus` directly
 * against `'pending'` or `'failed'` outside the canonical module silently
 * drops `pending_index` / `failed_index` rows in polling, retry, or badge UI.
 *
 * All parse_status predicates must live in `utils/knowledgeProcessingStatus.ts`
 * (re-exported by `views/knowledge/documentIndexStatus.ts` for compatibility).
 * `summary_status` is intentionally distinct from `parse_status` and excluded.
 */
const SRC_ROOT = join(dirname(fileURLToPath(import.meta.url)), '..', '..')
const EXTS = new Set(['.vue', '.ts', '.tsx', '.js', '.mjs'])
const CANONICAL_STATUS_FILES = new Set(['utils/knowledgeProcessingStatus.ts'])

const RULES = [
  {
    name: 'raw-parse-status-comparison',
    why: 'Use canonical helpers from @/utils/knowledgeProcessingStatus (isPendingParseStatus / isFailedParseStatus / isParseInFlight / isActiveProcessingStatus / isScheduledPendingIndexStatus) instead of raw parse_status === "pending"|"failed" checks.',
    patterns: [
      /\b(?:parse_status|parseStatus)\s*(?:===?|!==?)\s*['"](?:pending|failed|pending_index|failed_index)['"]/g,
      /['"](?:pending|failed|pending_index|failed_index)['"]\s*(?:===?|!==?)\s*[A-Za-z0-9_.?]*\b(?:parse_status|parseStatus)\b/g,
    ],
  },
  {
    name: 'raw-parse-status-switch',
    why: 'Do not switch directly on parse_status/parseStatus for pending/failed cases outside utils/knowledgeProcessingStatus.ts; use the canonical predicates instead.',
    patterns: [
      /switch\s*\([^)]*\b(?:parse_status|parseStatus)\b[^)]*\)\s*\{[\s\S]*?case\s+['"](?:pending|failed|pending_index|failed_index)['"]\s*:/g,
    ],
  },
  {
    name: 'duplicate-inflight-status-set',
    why: 'Do not duplicate in-flight parse status Sets; import isParseInFlight / isIndexingInFlight from @/utils/knowledgeProcessingStatus.',
    patterns: [
      /new\s+Set\s*\(\s*\[[^\]]*['"]pending(?:_index)?['"][^\]]*['"]processing['"][^\]]*\]\s*\)/g,
    ],
  },
]

function* walk(dir) {
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (name === 'node_modules' || name === 'test-utils') continue
    if (statSync(full).isDirectory()) {
      yield* walk(full)
    } else if (EXTS.has(full.slice(full.lastIndexOf('.'))) && !/\.test\./.test(name)) {
      yield full
    }
  }
}

// Blank out comments while keeping newlines so reported line numbers stay accurate.
function stripComments(text) {
  const blank = (m) => m.replace(/[^\n]/g, ' ')
  return text
    .replace(/\/\*[\s\S]*?\*\//g, blank)
    .replace(/<!--[\s\S]*?-->/g, blank)
    .replace(/(^|[ \t])\/\/[^\n]*/gm, blank)
}

function findRuleHitsInText(rel, rawText, rule) {
  const text = stripComments(rawText)
  const hits = []
  for (const pattern of rule.patterns) {
    for (const m of text.matchAll(pattern)) {
      const line = text.slice(0, m.index).split('\n').length
      const snippet = text.split('\n')[line - 1].trim().slice(0, 120)
      hits.push({ rel, line, snippet })
    }
  }
  return hits
}

const sources = (() => {
  const list = []
  for (const file of walk(SRC_ROOT)) {
    const rel = relative(SRC_ROOT, file).replaceAll('\\', '/')
    if (!CANONICAL_STATUS_FILES.has(rel)) {
      list.push({ rel, text: readFileSync(file, 'utf8') })
    }
  }
  return list
})()

for (const rule of RULES) {
  test(`parse_status guard: ${rule.name} has zero occurrences outside utils/knowledgeProcessingStatus.ts`, () => {
    const hits = []
    for (const { rel, text } of sources) {
      hits.push(...findRuleHitsInText(rel, text, rule))
    }
    assert.equal(
      hits.length,
      0,
      `${rule.name}: found ${hits.length} raw parse_status check(s) outside utils/knowledgeProcessingStatus.ts.\n${rule.why}\n${hits.map((h) => `  ${h.rel}:${h.line}  ${h.snippet}`).join('\n')}`,
    )
  })
}

test('parse_status guard: patterns catch raw parse_status checks while leaving summary_status distinct', () => {
  const cmpRule = RULES[0]
  assert.equal(findRuleHitsInText('fake.vue', "if (item.parse_status === 'pending') {}", cmpRule).length, 1)
  assert.equal(findRuleHitsInText('fake.vue', "if (item.parse_status === 'failed') {}", cmpRule).length, 1)
  assert.equal(findRuleHitsInText('fake.vue', "if ('failed' !== row.parseStatus) {}", cmpRule).length, 1)
  assert.equal(findRuleHitsInText('fake.vue', "if (item.parse_status === 'pending_index') {}", cmpRule).length, 1)
  assert.equal(findRuleHitsInText('fake.vue', "if (item.summary_status === 'pending' || item.summary_status === 'processing') {}", cmpRule).length, 0)
  assert.equal(findRuleHitsInText('fake.vue', "card.parse_status = 'pending'", cmpRule).length, 0)

  const switchRule = RULES[1]
  assert.equal(
    findRuleHitsInText('fake.ts', "switch (item.parseStatus) { case 'failed': return 'failed' }", switchRule).length,
    1,
  )
  assert.equal(
    findRuleHitsInText('fake.ts', "switch (item.transfer) { case 'failed': return 'failed' }", switchRule).length,
    0,
  )

  const setRule = RULES[2]
  assert.equal(
    findRuleHitsInText('fake.vue', "const S = new Set(['pending', 'pending_index', 'processing', 'finalizing'])", setRule).length,
    1,
  )
})

test('parse_status guard: documentIndexStatus re-exports canonical knowledgeProcessingStatus predicates', () => {
  assert.equal(compatIndexStatus.isPendingIndexStatus, canonicalStatus.isPendingIndexStatus)
  assert.equal(compatIndexStatus.isFailedIndexStatus, canonicalStatus.isFailedIndexStatus)
  assert.equal(compatIndexStatus.isIndexingInFlight, canonicalStatus.isIndexingInFlight)
  assert.equal(compatIndexStatus.canOneClickReindex, canonicalStatus.canOneClickReindex)
})
