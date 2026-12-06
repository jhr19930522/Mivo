import assert from 'node:assert/strict'
import test from 'node:test'
import { createRenderer, defineComponent } from 'vue'
import { provideChatReferencesDrawer, type ChatReferencesDrawerContext } from './useChatReferencesDrawer.ts'

function mountDrawer(): { drawer: ChatReferencesDrawerContext; unmount: () => void } {
  let drawer!: ChatReferencesDrawerContext
  const renderer = createRenderer<object, object>({
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    insert() {},
    remove() {},
    setElementText() {},
    setText() {},
    patchProp() {},
    parentNode: () => null,
    nextSibling: () => null,
  })
  const app = renderer.createApp(
    defineComponent({
      setup() {
        drawer = provideChatReferencesDrawer()
        return () => null
      },
    }),
  )
  app.mount({})
  return { drawer, unmount: () => app.unmount() }
}

test('persistent split mode docks the panel open, resets source on close, and closes cleanly when disabled', (t) => {
  const { drawer, unmount } = mountDrawer()
  t.after(unmount)

  assert.equal(drawer.visible.value, false)
  assert.equal(drawer.persistentSplit.value, false)

  drawer.setPersistentSplit(true)
  assert.equal(drawer.persistentSplit.value, true)
  assert.equal(drawer.visible.value, true)

  drawer.open({
    references: [],
    highlight: {
      knowledgeId: 'doc-reg-1',
      knowledgeBaseId: 'kb-reg',
      documentTitle: '授信管理办法',
      clauseKey: 'art_20_p2',
      clauseLabel: '第二十条第二款',
      openSource: true,
    },
  })
  assert.equal(drawer.source.value?.knowledgeId, 'doc-reg-1')
  assert.equal(drawer.source.value?.clauseKey, 'art_20_p2')
  assert.equal(drawer.source.value?.clauseLabel, '第二十条第二款')

  // Session reset calls close(): clears current source but stays docked in persistent split mode
  drawer.close()
  assert.equal(drawer.source.value, null)
  assert.equal(drawer.visible.value, true)

  // Exiting Review Mode disables persistent split and collapses empty pane
  drawer.setPersistentSplit(false)
  assert.equal(drawer.persistentSplit.value, false)
  assert.equal(drawer.visible.value, false)
})
