import assert from 'node:assert/strict'
import test from 'node:test'
import { defineComponent, h } from 'vue'
import {
  allHostElements,
  flush,
  hostTextOf,
  mountSfcView,
} from '../test-utils/vueFixture.ts'
import zhCNChat from '../i18n/locales/zh-CN/chat.ts'
import zhCNCommon from '../i18n/locales/zh-CN/common.ts'

const messages = {
  'zh-CN': {
    ...zhCNCommon,
    ...zhCNChat,
  },
}

const dialogStub = defineComponent({
  name: 't-dialog',
  props: { visible: Boolean, header: String },
  setup(props, { slots }) {
    return () =>
      props.visible
        ? h('div', { class: 'stub-dialog' }, [
            h('div', { class: 'stub-dialog-header' }, props.header),
            slots.default?.(),
            slots.footer?.(),
          ])
        : null
  },
})

const buttonStub = defineComponent({
  name: 't-button',
  props: { disabled: Boolean, loading: Boolean, theme: String },
  emits: ['click'],
  setup(props, { slots, emit }) {
    return () =>
      h(
        'button',
        {
          disabled: props.disabled,
          'data-theme': props.theme || '',
          onClick: () => emit('click'),
        },
        slots.default?.(),
      )
  },
})

const inputStub = defineComponent({
  name: 't-input',
  props: { modelValue: String, placeholder: String },
  emits: ['update:modelValue', 'change'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        value: props.modelValue,
        placeholder: props.placeholder,
        onInput: (v: string) => emit('update:modelValue', v),
      })
  },
})

const textareaStub = defineComponent({
  name: 't-textarea',
  props: { modelValue: String, placeholder: String },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('textarea', {
        value: props.modelValue,
        placeholder: props.placeholder,
        onInput: (v: string) => emit('update:modelValue', v),
      })
  },
})

const checkboxStub = defineComponent({
  name: 't-checkbox',
  props: { modelValue: Boolean },
  emits: ['update:modelValue'],
  setup(props, { slots, emit }) {
    return () =>
      h(
        'label',
        {
          'data-checked': String(Boolean(props.modelValue)),
          onClick: () => emit('update:modelValue', !props.modelValue),
        },
        slots.default?.(),
      )
  },
})

function mountModal(options: {
  target: Record<string, unknown>
  createFn: (payload: any) => Promise<any>
  clauseFn?: (knowledgeId: string, clauseKey: string) => Promise<any>
}) {
  const notices: Array<{ kind: string; text: string }> = []
  const emitted: Array<{ event: string; payload: unknown }> = []

  const mounted = mountSfcView(new URL('./CitationCorrectionModal.vue', import.meta.url), {
    cache: false,
    locale: 'zh-CN',
    messages,
    props: {
      visible: true,
      target: options.target,
      'onUpdate:visible': (value: boolean) => emitted.push({ event: 'update:visible', payload: value }),
      onSubmitted: (value: unknown) => emitted.push({ event: 'submitted', payload: value }),
    },
    dependencies: {
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (text: string) => notices.push({ kind: 'success', text }),
          warning: (text: string) => notices.push({ kind: 'warning', text }),
          error: (text: string) => notices.push({ kind: 'error', text }),
        },
      },
      '@/api/training': {
        createCitationCorrection: options.createFn,
      },
      '@/api/regulation': {
        getRegulationClause:
          options.clauseFn ||
          (async () => ({
            success: true,
            data: {
              breadcrumb: '第二章 > 第十二条',
              label: '第十二条',
              chunks: [{ content: '商业银行开展风险参与业务应当遵守审慎经营规则。' }],
            },
          })),
      },
    },
    stubComponents: ['t-dialog', 't-textarea'],
  })

  // Replace default generic stubs with interactive stubs in a fresh app using loadSfcView directly
  mounted.unmount()
  return { notices, emitted }
}

import { createHostElement, createHostRenderer, loadSfcView } from '../test-utils/vueFixture.ts'
import * as vueI18n from 'vue-i18n'

function mountInteractiveModal(options: {
  target: Record<string, unknown>
  createFn: (payload: any) => Promise<any>
  clauseFn?: (knowledgeId: string, clauseKey: string) => Promise<any>
}) {
  const notices: Array<{ kind: string; text: string }> = []
  const emitted: Array<{ event: string; payload: unknown }> = []

  const component = loadSfcView(new URL('./CitationCorrectionModal.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (text: string) => notices.push({ kind: 'success', text }),
          warning: (text: string) => notices.push({ kind: 'warning', text }),
          error: (text: string) => notices.push({ kind: 'error', text }),
        },
      },
      '@/api/training': {
        createCitationCorrection: options.createFn,
      },
      '@/api/regulation': {
        getRegulationClause:
          options.clauseFn ||
          (async () => ({
            success: true,
            data: {
              breadcrumb: '第二章 > 第十二条',
              label: '第十二条',
              chunks: [{ content: '商业银行开展风险参与业务应当遵守审慎经营规则。' }],
            },
          })),
      },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component, {
    visible: true,
    target: options.target,
    'onUpdate:visible': (value: boolean) => emitted.push({ event: 'update:visible', payload: value }),
    onSubmitted: (value: unknown) => emitted.push({ event: 'submitted', payload: value }),
  })
  app.use(vueI18n.createI18n({ legacy: false, locale: 'zh-CN', messages }))
  app.component('t-dialog', dialogStub)
  app.component('t-button', buttonStub)
  app.component('t-input', inputStub)
  app.component('t-textarea', textareaStub)
  app.component('t-checkbox', checkboxStub)
  app.component('t-icon', defineComponent({ name: 't-icon', setup: () => () => h('i') }))

  const root = createHostElement('root')
  app.mount(root)
  return { root, notices, emitted, unmount: () => app.unmount() }
}

test('CitationCorrectionModal prefills target, previews bound clause, and submits payload', async (t) => {
  const submittedPayloads: any[] = []
  const clauseCalls: Array<[string, string]> = []
  const m = mountInteractiveModal({
    target: {
      sessionId: 'sess-7',
      messageId: 'msg-9',
      query: '风险参与是否属于信贷资产转让？',
      wrongKnowledgeId: 'doc-wrong',
      wrongDocumentTitle: '信贷资产转让管理办法',
      wrongClauseKey: 'art_5',
      wrongClauseLabel: '第五条',
    },
    createFn: async (payload) => {
      submittedPayloads.push(payload)
      return {
        success: true,
        data: { correction: { id: 'corr-1', ...payload }, training_sample_id: 'sample-1' },
      }
    },
    clauseFn: async (knowledgeId, clauseKey) => {
      clauseCalls.push([knowledgeId, clauseKey])
      return {
        success: true,
        data: {
          breadcrumb: '第二章 > 第十二条',
          label: '第十二条',
          chunks: [{ content: '商业银行开展风险参与业务应当遵守审慎经营规则。' }],
        },
      }
    },
  })
  t.after(m.unmount)
  await flush()

  const text = hostTextOf(m.root)
  assert.ok(text.includes('信贷资产转让管理办法'))
  assert.ok(text.includes('第五条 (art_5)'))

  // Fill correct document & clause and preview
  const inputs = allHostElements(m.root).filter((el) => el.tag === 'input')
  assert.equal(inputs.length, 2)
  inputs[0]!.props.onInput('doc-right')
  inputs[1]!.props.onInput('art_12')
  await flush()

  const previewBtn = allHostElements(m.root).find(
    (el) => el.tag === 'button' && hostTextOf(el).includes('预览条款'),
  )
  assert.ok(previewBtn)
  previewBtn.props.onClick()
  await flush()

  assert.deepEqual(clauseCalls, [['doc-right', 'art_12']])
  assert.ok(hostTextOf(m.root).includes('第二章 > 第十二条'))

  // Toggle trap candidate checkbox
  const trapLabel = allHostElements(m.root).find(
    (el) => el.tag === 'label' && hostTextOf(el).includes('推荐进入黄金集陷阱题'),
  )
  assert.ok(trapLabel)
  trapLabel.props.onClick()
  await flush()

  // Submit
  const submitBtn = allHostElements(m.root).find(
    (el) => el.tag === 'button' && hostTextOf(el).includes('提交引用纠偏'),
  )
  assert.ok(submitBtn)
  submitBtn.props.onClick()
  await flush()

  assert.deepEqual(submittedPayloads, [
    {
      session_id: 'sess-7',
      message_id: 'msg-9',
      query: '风险参与是否属于信贷资产转让？',
      wrong_knowledge_id: 'doc-wrong',
      wrong_clause_key: 'art_5',
      correct_knowledge_id: 'doc-right',
      correct_clause_key: 'art_12',
      is_trap_candidate: true,
    },
  ])
  assert.equal(m.notices[0]?.kind, 'success')
  assert.ok(m.emitted.some((e) => e.event === 'submitted'))
  assert.ok(m.emitted.some((e) => e.event === 'update:visible' && e.payload === false))
})

test('CitationCorrectionModal surfaces clear Editor-required alert on HTTP 403', async (t) => {
  const m = mountInteractiveModal({
    target: {
      query: '拨备覆盖率最低标准是多少？',
      wrongKnowledgeId: 'doc-1',
      chunkId: 'chunk-fallback-1',
    },
    createFn: async () => {
      throw { $httpStatus: 403, message: 'forbidden' }
    },
  })
  t.after(m.unmount)
  await flush()

  const submitBtn = allHostElements(m.root).find(
    (el) => el.tag === 'button' && hostTextOf(el).includes('提交引用纠偏'),
  )
  assert.ok(submitBtn)
  submitBtn.props.onClick()
  await flush()

  const rendered = hostTextOf(m.root)
  assert.ok(rendered.includes('需要编辑者及以上权限'))
  assert.ok(rendered.includes('Editor'))
  assert.equal(m.emitted.some((e) => e.event === 'update:visible' && e.payload === false), false)
})

// Keep smoke check using mountSfcView helper so exported helper stays exercised
test('CitationCorrectionModal mounts cleanly with mountSfcView default stubs', () => {
  const result = mountModal({
    target: { wrongKnowledgeId: 'doc-1', wrongClauseKey: 'art_1', query: 'q' },
    createFn: async () => ({ success: true, data: {} }),
  })
  assert.deepEqual(result.notices, [])
})
