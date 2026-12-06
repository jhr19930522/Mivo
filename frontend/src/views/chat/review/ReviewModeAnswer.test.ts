import assert from 'node:assert/strict'
import test from 'node:test'
import {
  allHostElements,
  hostClassesOf,
  hostTextOf,
  mountSfcView,
} from '../../../test-utils/vueFixture.ts'
import enChat from '../../../i18n/locales/en-US/chat.ts'

const viewUrl = new URL('./ReviewModeAnswer.vue', import.meta.url)

const SAMPLE_REVIEW_MARKDOWN = [
  '## 意图拆解',
  '审查单笔超限授信审批流程。',
  '',
  '## 适用法规',
  '依据管理办法第二十条 <kb doc="授信办法" chunk_id="c1" clause_key="art_20" clause_label="第二十条"/>。',
  '',
  '## 结论',
  '- 单笔超过 500 万元须报董事会审批 <kb doc="授信办法" chunk_id="c1" clause_key="art_20" clause_label="第二十条"/>。',
  '- 建议同步补充客户近三年财务审计报告。',
].join('\n')

test('ReviewModeAnswer renders structured cards and highlights uncited conclusion statements', (t) => {
  const renderedCalls: string[] = []
  const mounted = mountSfcView(viewUrl, {
    props: {
      content: SAMPLE_REVIEW_MARKDOWN,
      renderMarkdown: (md: string) => {
        renderedCalls.push(md)
        return `<p>${md}</p>`
      },
      streaming: false,
    },
    messages: { 'en-US': enChat },
    locale: 'en-US',
    dependencies: {
      '@/directives/stableHtml': {
        vStableHtml: {
          mounted(el: any, binding: any) {
            el.props['data-html'] = binding.value
          },
          updated(el: any, binding: any) {
            el.props['data-html'] = binding.value
          },
        },
      },
    },
  })
  t.after(mounted.unmount)

  const elements = allHostElements(mounted.root)
  const sections = elements.filter((el) => el.props['data-review-section'])
  assert.deepEqual(
    sections.map((el) => el.props['data-review-section']),
    ['intent', 'regulations', 'conclusion'],
  )

  const conclusionItems = elements.filter((el) => hostClassesOf(el).includes('review-conclusion-item'))
  assert.equal(conclusionItems.length, 2)
  assert.equal(conclusionItems[0]!.props['data-uncited'], 'false')
  assert.equal(conclusionItems[1]!.props['data-uncited'], 'true')
  assert.ok(hostClassesOf(conclusionItems[1]!).includes('is-uncited'))

  const banner = elements.find((el) => hostClassesOf(el).includes('review-uncited-banner'))
  assert.ok(banner, 'uncited warning banner must render when a conclusion lacks a citation')
  assert.ok(hostTextOf(mounted.root).includes('Uncited'))
  assert.ok(renderedCalls.some((md) => md.includes('clause_key="art_20"')))
})

test('ReviewModeAnswer suppresses uncited highlight while streaming and falls back cleanly for plain markdown', (t) => {
  const streamingView = mountSfcView(viewUrl, {
    props: {
      content: SAMPLE_REVIEW_MARKDOWN,
      renderMarkdown: (md: string) => `<p>${md}</p>`,
      streaming: true,
    },
    messages: { 'en-US': enChat },
    locale: 'en-US',
    dependencies: {
      '@/directives/stableHtml': { vStableHtml: {} },
    },
  })
  t.after(streamingView.unmount)

  const streamingItems = allHostElements(streamingView.root).filter((el) =>
    hostClassesOf(el).includes('review-conclusion-item'),
  )
  assert.ok(streamingItems.every((el) => el.props['data-uncited'] === 'false'))

  const plainView = mountSfcView(viewUrl, {
    props: {
      content: 'Plain conversational reply without review headings.',
      renderMarkdown: (md: string) => `<p>${md}</p>`,
      streaming: false,
    },
    messages: { 'en-US': enChat },
    locale: 'en-US',
    dependencies: {
      '@/directives/stableHtml': { vStableHtml: {} },
    },
  })
  t.after(plainView.unmount)

  const sections = allHostElements(plainView.root).filter((el) => el.props['data-review-section'])
  assert.equal(sections.length, 0)
  assert.ok(
    allHostElements(plainView.root).some((el) => hostClassesOf(el).includes('ai-markdown-template')),
  )
})
