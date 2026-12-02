import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildSearchHitLocateRequest,
  formatSearchHitAnchorLabel,
  normalizeConvertedOfficeLocators,
  type SearchHitLike,
} from './searchHitLocate'

test('builds exact SourceLocateRequest for native PDF search hits and checks source_hash', () => {
  const hit: SearchHitLike = {
    id: 'chunk-pdf-1',
    knowledge_id: 'doc-pdf',
    content: '本地 RTX 5060 显存预算严格控制在 8 GB 以内。',
    matched_content: '显存预算严格控制在 8 GB 以内',
    source_locators: [
      {
        type: 'pdf',
        mapping: 'exact',
        page: 4,
        source_hash: 'hash-v1',
        quote: '本地 RTX 5060 显存预算严格控制在 8 GB 以内。',
      },
    ],
  }

  const req = buildSearchHitLocateRequest(hit, {
    query: '显存预算',
    token: 1,
    documentFileHash: 'hash-v1',
    isConvertedOfficePdf: false,
  })
  assert.equal(req.unavailable, false)
  assert.equal(req.token, 1)
  assert.equal(req.locators.length, 1)
  assert.equal(req.locators[0]?.type, 'pdf')
  assert.equal(req.locators[0]?.page, 4)
  assert.equal(req.sentence, '显存预算严格控制在 8 GB 以内')
  assert.equal(req.sourceMarkdown, hit.content)

  // Native PDF with replaced original file hash must still detect staleness.
  const stale = buildSearchHitLocateRequest(hit, {
    query: '显存预算',
    token: 2,
    documentFileHash: 'hash-v2',
    isConvertedOfficePdf: false,
  })
  assert.equal(stale.unavailable, true)
  assert.deepEqual(stale.locators, [])
})

test('does NOT mark converted Word/PPT preview PDF locators stale on source_hash mismatch and upgrades slide locators', () => {
  const docxHit: SearchHitLike = {
    id: 'chunk-docx-1',
    knowledge_id: 'doc-docx',
    content: '第三季度上线觅知一期核心检索能力。',
    source_locators: [
      {
        type: 'pdf',
        mapping: 'exact',
        page: 3,
        source_hash: 'converted-pdf-hash',
        quote: '第三季度上线觅知一期核心检索能力。',
      },
    ],
  }

  const req = buildSearchHitLocateRequest(docxHit, {
    query: '核心检索',
    token: 7,
    documentFileHash: 'original-docx-hash',
    isConvertedOfficePdf: true,
  })
  assert.equal(req.unavailable, false)
  assert.equal(req.locators[0]?.type, 'pdf')
  assert.equal(req.locators[0]?.page, 3)

  // Legacy PPTX slide locators upgrade cleanly to 1:1 preview PDF pages.
  const upgraded = normalizeConvertedOfficeLocators(
    [{ type: 'slide', mapping: 'exact', slide: 5, quote: '架构总览' }],
    true,
  )
  assert.equal(upgraded[0]?.type, 'pdf')
  assert.equal(upgraded[0]?.page, 5)
  assert.equal(upgraded[0]?.mapping, 'exact')
})

test('preserves Markdown/TXT/Code line_start..line_end and Excel sheet+row anchors and synthesizes from anchor fallback', () => {
  const codeHit: SearchHitLike = {
    id: 'chunk-go-1',
    knowledge_id: 'doc-go',
    content: 'func CheckSpaceRole() bool {\n\treturn true\n}',
    source_locators: [
      {
        type: 'text',
        mapping: 'exact',
        start: 80,
        end: 122,
        line_start: 10,
        line_end: 12,
        quote: 'func CheckSpaceRole() bool { return true }',
      },
    ],
  }
  const codeReq = buildSearchHitLocateRequest(codeHit, { query: 'CheckSpaceRole', token: 3 })
  assert.equal(codeReq.locators[0]?.type, 'text')
  assert.equal(codeReq.locators[0]?.line_start, 10)
  assert.equal(codeReq.locators[0]?.line_end, 12)
  assert.equal(codeReq.locators[0]?.start, 80)
  assert.equal(codeReq.locators[0]?.end, 122)

  // Anchor-only fallback (no source_locators array) synthesizes exact locator.
  const excelAnchorHit: SearchHitLike = {
    id: 'chunk-xlsx-1',
    knowledge_id: 'doc-xlsx',
    content: '| 研发部 | 120万 |',
    anchor: {
      type: 'sheet',
      sheet: '研发预算',
      row_start: 5,
      row_end: 7,
      excerpt: '| 研发部 | 120万 |',
    },
  }
  const excelReq = buildSearchHitLocateRequest(excelAnchorHit, { query: '研发部', token: 4 })
  assert.equal(excelReq.locators.length, 1)
  assert.equal(excelReq.locators[0]?.type, 'sheet')
  assert.equal(excelReq.locators[0]?.mapping, 'exact')
  assert.equal(excelReq.locators[0]?.sheet, '研发预算')
  assert.equal(excelReq.locators[0]?.row_start, 5)
  assert.equal(excelReq.locators[0]?.row_end, 7)
})

test('formatSearchHitAnchorLabel formats concise badges for PDF, Excel, and Text/Code hits', () => {
  const t = (key: string, params?: Record<string, unknown>) => {
    if (key === 'searchAnchor.pageBadge') return `P.${params?.page}`
    if (key === 'searchAnchor.sheetRowBadge') return `${params?.sheet} · R${params?.rows}`
    if (key === 'searchAnchor.rowBadge') return `R${params?.rows}`
    if (key === 'searchAnchor.lineBadge') return `L${params?.lines}`
    return key
  }

  assert.equal(
    formatSearchHitAnchorLabel({ source_locators: [{ type: 'pdf', page: 6 }] }, t),
    'P.6',
  )
  assert.equal(
    formatSearchHitAnchorLabel({ anchor: { type: 'sheet', sheet: '汇总', row_start: 4, row_end: 6 } }, t),
    '汇总 · R4-6',
  )
  assert.equal(
    formatSearchHitAnchorLabel({ anchor: { type: 'sheet', row_start: 3, row_end: 3 } }, t),
    'R3',
  )
  assert.equal(
    formatSearchHitAnchorLabel({ source_locators: [{ type: 'text', line_start: 12, line_end: 15 }] }, t),
    'L12-15',
  )
  assert.equal(formatSearchHitAnchorLabel({}, t), '')
})
