import assert from 'node:assert/strict'
import test from 'node:test'
import enUS from '../../../i18n/locales/en-US'
import { allHostElements, hostClassesOf, hostTextOf, mountSfcView } from '../../../test-utils/vueFixture.ts'

/**
 * The document list and card grid are rendered for real here via the shared
 * vueFixture SFC host renderer. The host tree is enough to assert row order
 * and click behavior without hand-maintaining per-test dependency allowlists.
 */

function mountView(file: URL, props: Record<string, unknown>) {
  return mountSfcView(file, {
    locale: 'en-US',
    messages: { 'en-US': enUS },
    props: {
      canEdit: false,
      canDownload: false,
      canMutateKnowledge: false,
      moveMenuMode: 'normal',
      moveTargetKbs: [],
      moveTargetsLoading: false,
      moveSelectedTargetName: '',
      moveMode: 'reuse_vectors',
      moveSubmitting: false,
      ...props,
    },
  })
}

const folder = {
  path: '培训材料库/2024使用培训视频',
  name: '2024使用培训视频',
  document_count: 1,
  total_count: 1,
}

const documents = [
  { id: 'doc-1', file_name: '天诛渗透攻防平台用户手册V202403', parse_status: 'completed', file_type: 'pdf' },
  { id: 'doc-2', file_name: '【使用必看】天诛2024新版本', parse_status: 'completed', file_type: 'pdf' },
]

function mountList(overrides: Record<string, unknown> = {}) {
  return mountView(new URL('./DocumentListView.vue', import.meta.url), {
    items: documents,
    subFolders: [folder],
    kbId: 'kb',
    selectedIds: new Set<string>(),
    traceVisibleIds: {},
    ...overrides,
  })
}

function mountCards(overrides: Record<string, unknown> = {}) {
  return mountView(new URL('./DocumentCardView.vue', import.meta.url), {
    items: documents,
    subFolders: [folder],
    kbId: 'kb',
    selectedIds: new Set<string>(),
    batchMode: false,
    traceAvailableById: {},
    ...overrides,
  })
}

test('the list renders folder tiles above the document table', () => {
  const opened: string[] = []
  const view = mountList({ onOpenFolder: (path: string) => opened.push(path) })
  try {
    const folderTiles = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('doc-folder-tile'))
    const documentRows = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('doc-list-row'))

    assert.equal(folderTiles.length, 1)
    assert.equal(documentRows.length, 2)
    assert.equal(folderTiles[0].props['data-folder-path'], folder.path)
    assert.match(hostTextOf(folderTiles[0]), /2024使用培训视频/)
    const headings = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('doc-section-header'))
    assert.equal(headings.length, 2)
    assert.match(hostTextOf(headings[0]), /Folders|文件夹/)
    assert.match(hostTextOf(headings[1]), /Documents|文档/)
    assert.equal(
      allHostElements(folderTiles[0]).filter((element) => hostClassesOf(element).includes('doc-list-check')).length,
      0,
    )
    assert.equal(
      documentRows.filter((row) => row.props['data-folder-path'] !== undefined).length,
      0,
      'folders are not table rows',
    )

    folderTiles[0].props.onClick({ stopPropagation() {} })
    assert.deepEqual(opened, [folder.path])
  } finally {
    view.unmount()
  }
})

test('the card grid renders one folder tile above the document cards', () => {
  const opened: string[] = []
  const view = mountCards({ onOpenFolder: (path: string) => opened.push(path) })
  try {
    const folderTiles = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('doc-folder-tile'))
    const documentCards = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('knowledge-card'))

    assert.equal(folderTiles.length, 1)
    assert.equal(documentCards.length, 2)
    assert.equal(folderTiles[0].props['data-folder-path'], folder.path)
    assert.match(hostTextOf(folderTiles[0]), /2024使用培训视频/)
    const headings = allHostElements(view.root).filter((element) => hostClassesOf(element).includes('doc-section-header'))
    assert.equal(headings.length, 2)
    assert.match(hostTextOf(headings[0]), /Folders|文件夹/)
    assert.match(hostTextOf(headings[1]), /Documents|文档/)
    assert.equal(
      allHostElements(view.root).find((element) => hostClassesOf(element).includes('knowledge-card') && element.props['data-folder-path']),
      undefined,
      'folders are not document cards',
    )

    folderTiles[0].props.onClick({ stopPropagation() {} })
    assert.deepEqual(opened, [folder.path])
  } finally {
    view.unmount()
  }
})

test('no folder rows or cards are rendered when the caller filters them out', () => {
  const list = mountList({ subFolders: [] })
  try {
    const rows = allHostElements(list.root).filter((element) => hostClassesOf(element).includes('doc-list-row'))
    assert.equal(allHostElements(list.root).filter((element) => hostClassesOf(element).includes('doc-folder-tile')).length, 0)
    assert.equal(rows.filter((row) => row.props['data-folder-path'] !== undefined).length, 0)
    assert.equal(rows.length, 2)
    assert.equal(allHostElements(list.root).filter((element) => hostClassesOf(element).includes('doc-section-header')).length, 0)
  } finally {
    list.unmount()
  }

  const cards = mountCards({ subFolders: [] })
  try {
    const folderTiles = allHostElements(cards.root).filter((element) => hostClassesOf(element).includes('doc-folder-tile'))
    const cardElements = allHostElements(cards.root).filter((element) => hostClassesOf(element).includes('knowledge-card'))
    assert.equal(folderTiles.length, 0)
    assert.equal(cardElements.length, 2)
    assert.equal(allHostElements(cards.root).filter((element) => hostClassesOf(element).includes('doc-section-header')).length, 0)
  } finally {
    cards.unmount()
  }
})

test('an absent folder list renders no folder rows and does not crash', () => {
  const list = mountList({ subFolders: undefined })
  try {
    const rows = allHostElements(list.root).filter((element) => hostClassesOf(element).includes('doc-list-row'))
    assert.equal(rows.length, 2)
  } finally {
    list.unmount()
  }

  const cards = mountCards({ subFolders: undefined })
  try {
    const cardElements = allHostElements(cards.root).filter((element) => hostClassesOf(element).includes('knowledge-card'))
    assert.equal(cardElements.length, 2)
  } finally {
    cards.unmount()
  }
})

test('folder tiles expose delete button only when canDeleteFolder is true and emit delete-folder without opening', () => {
  const hiddenList = mountList({ canDeleteFolder: false })
  try {
    const delButtons = allHostElements(hiddenList.root).filter((el) => hostClassesOf(el).includes('doc-folder-tile__delete'))
    assert.equal(delButtons.length, 0)
  } finally {
    hiddenList.unmount()
  }

  for (const mountFn of [mountList, mountCards]) {
    const opened: string[] = []
    const deleted: any[] = []
    const view = mountFn({
      canDeleteFolder: true,
      onOpenFolder: (path: string) => opened.push(path),
      onDeleteFolder: (entry: any) => deleted.push(entry),
    })
    try {
      const delButtons = allHostElements(view.root).filter((el) => hostClassesOf(el).includes('doc-folder-tile__delete'))
      assert.equal(delButtons.length, 1)
      let stopped = false
      delButtons[0].props.onClick({ stopPropagation() { stopped = true } })
      assert.equal(stopped, true)
      assert.equal(opened.length, 0)
      assert.deepEqual(deleted.map((d) => d.path), [folder.path])
    } finally {
      view.unmount()
    }
  }
})
