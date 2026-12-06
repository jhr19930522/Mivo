import assert from 'node:assert/strict'
import test from 'node:test'
import { nextTick } from 'vue'
import {
  allHostElements,
  hostClassesOf,
  hostTextOf,
  mountSfcView,
} from '../../../test-utils/vueFixture.ts'
import enChat from '../../../i18n/locales/en-US/chat.ts'

const viewUrl = new URL('./ReviewFilterBar.vue', import.meta.url)

test('ReviewFilterBar defaults to collapsed with include_repealed and include_not_yet_effective OFF and emits RegulationFilter updates', async (t) => {
  const emitted: any[] = []
  const mounted = mountSfcView(viewUrl, {
    props: {
      modelValue: { include_repealed: false, include_not_yet_effective: false },
      'onUpdate:modelValue': (val: any) => emitted.push(val),
    },
    messages: { 'en-US': enChat },
    locale: 'en-US',
  })
  t.after(mounted.unmount)

  assert.equal(
    allHostElements(mounted.root).some((el) => hostClassesOf(el).includes('review-filter-bar__panel')),
    false,
    'filter bar starts collapsed',
  )
  assert.ok(hostTextOf(mounted.root).includes('Effective & Partially Amended only'))

  // Expand the collapsible filter bar
  const toggleBtn = allHostElements(mounted.root).find((el) =>
    hostClassesOf(el).includes('review-filter-bar__toggle'),
  )!
  toggleBtn.props.onClick()
  await nextTick()

  const elements = allHostElements(mounted.root)
  const repealedBox = elements.find((el) => el.props['data-filter-field'] === 'include_repealed')!
  const notYetBox = elements.find((el) => el.props['data-filter-field'] === 'include_not_yet_effective')!
  const docNumbersInput = elements.find((el) => el.props['data-filter-field'] === 'doc_numbers')!
  const effectiveFromInput = elements.find((el) => el.props['data-filter-field'] === 'effective_from')!
  const businessLinesInput = elements.find((el) => el.props['data-filter-field'] === 'business_lines')!

  assert.equal(repealedBox.props.checked ?? false, false)
  assert.equal(notYetBox.props.checked ?? false, false)

  // Toggle include_repealed ON
  repealedBox.props.onChange({ target: { checked: true } })
  await nextTick()
  assert.equal(emitted.at(-1)?.include_repealed, true)
  assert.equal(emitted.at(-1)?.include_not_yet_effective, false)

  // Fill doc_numbers, effective_from, business_lines
  docNumbersInput.props.onInput({ target: { value: '银保监发〔2023〕1号，金规〔2024〕2号' } })
  effectiveFromInput.props.onChange({ target: { value: '2023-06-01' } })
  businessLinesInput.props.onInput({ target: { value: '零售金融, 授信审批' } })
  await nextTick()

  assert.deepEqual(emitted.at(-1), {
    include_repealed: true,
    include_not_yet_effective: false,
    doc_numbers: ['银保监发〔2023〕1号', '金规〔2024〕2号'],
    effective_from: '2023-06-01',
    business_lines: ['零售金融', '授信审批'],
  })

  // Reset restores defaults cleanly
  const resetBtn = allHostElements(mounted.root).find((el) =>
    hostClassesOf(el).includes('review-filter-bar__reset'),
  )!
  resetBtn.props.onClick()
  await nextTick()
  assert.deepEqual(emitted.at(-1), {
    include_repealed: false,
    include_not_yet_effective: false,
  })
})
