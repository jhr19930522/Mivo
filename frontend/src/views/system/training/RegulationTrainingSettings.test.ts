import assert from 'node:assert/strict'
import test from 'node:test'
import { defineComponent, h } from 'vue'
import * as vueI18n from 'vue-i18n'
import {
  allHostElements,
  createHostElement,
  createHostRenderer,
  flush,
  hostTextOf,
  loadSfcView,
} from '../../../test-utils/vueFixture.ts'
import zhCNCommon from '../../../i18n/locales/zh-CN/common.ts'
import zhCNSystem from '../../../i18n/locales/zh-CN/system.ts'

const messages = {
  'zh-CN': {
    ...zhCNCommon,
    ...zhCNSystem,
  },
}

const tTabsStub = defineComponent({
  name: 't-tabs',
  props: { modelValue: String },
  emits: ['update:modelValue'],
  setup(_, { slots }) {
    return () => h('div', { class: 'stub-tabs' }, slots.default?.())
  },
})

const tTabPanelStub = defineComponent({
  name: 't-tab-panel',
  props: { value: String, label: String },
  setup(props, { slots }) {
    return () =>
      h('section', { class: 'stub-tab-panel', 'data-tab': props.value }, [
        h('div', { class: 'stub-tab-label' }, props.label),
        slots.default?.(),
      ])
  },
})

const tButtonStub = defineComponent({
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
          onClick: () => {
            if (!props.disabled) emit('click')
          },
        },
        slots.default?.(),
      )
  },
})

const tPopconfirmStub = defineComponent({
  name: 't-popconfirm',
  props: { content: String },
  emits: ['confirm'],
  setup(_, { slots, emit }) {
    return () =>
      h(
        'div',
        {
          class: 'stub-popconfirm',
          onConfirm: () => emit('confirm'),
        },
        slots.default?.(),
      )
  },
})

const tTagStub = defineComponent({
  name: 't-tag',
  props: { theme: String },
  setup(props, { slots }) {
    return () => h('span', { class: `stub-tag theme-${props.theme || 'default'}` }, slots.default?.())
  },
})

function registerCommonStubs(app: any) {
  app.use(vueI18n.createI18n({ legacy: false, locale: 'zh-CN', messages }))
  app.component('t-tabs', tTabsStub)
  app.component('t-tab-panel', tTabPanelStub)
  app.component('t-button', tButtonStub)
  app.component('t-popconfirm', tPopconfirmStub)
  app.component('t-tag', tTagStub)
  for (const name of ['t-icon', 't-input', 't-textarea', 't-select', 't-option', 't-checkbox', 't-loading']) {
    app.component(name, defineComponent({ name, setup: (_, { slots }) => () => h('span', slots.default?.()) }))
  }
}

test('RegulationTrainingSettings loads training config and renders all 4 canonical tabs', async (t) => {
  let configCalls = 0
  let modelListCalls = 0

  const component = loadSfcView(new URL('./RegulationTrainingSettings.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'tdesign-vue-next': { MessagePlugin: { error() {}, success() {}, warning() {} } },
      '@/api/model': {
        listModels: async () => {
          modelListCalls++
          return [{ id: 'model-teacher-1', name: 'deepseek-chat', display_name: 'DeepSeek Chat', type: 'KnowledgeQA' }]
        },
      },
      '@/api/training': {
        getTrainingConfig: async () => {
          configCalls++
          return {
            success: true,
            data: {
              teacher_model_id: 'model-teacher-1',
              reranker_active_version: 'reranker-v1',
              reranker_candidate_version: null,
              stats: {
                total_samples: 120,
                active_samples: 100,
                rejected_samples: 20,
                synthetic_samples: 85,
                correction_samples: 15,
                golden_count: 40,
                trap_count: 12,
              },
            },
          }
        },
      },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component)
  registerCommonStubs(app)
  const root = createHostElement('root')
  app.mount(root)
  t.after(() => app.unmount())
  await flush()

  assert.equal(configCalls, 1)
  assert.equal(modelListCalls, 1)
  const text = hostTextOf(root)
  assert.ok(text.includes('训练与模型'))
  assert.ok(text.includes('概览与造数'))
  assert.ok(text.includes('训练语料'))
  assert.ok(text.includes('黄金集'))
  assert.ok(text.includes('模型版本与热重载'))
})

test('TrainingOverviewTab displays KPIs, never-exported Golden Dataset notice, and invokes config/synthesis/export APIs', async (t) => {
  const apiCalls: Array<{ name: string; payload?: unknown }> = []

  const component = loadSfcView(new URL('./TrainingOverviewTab.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'tdesign-vue-next': { MessagePlugin: { error() {}, success() {}, warning() {} } },
      '@/api/training': {
        listTrainingExports: async () => ({
          success: true,
          data: [{ id: 'exp-1', sample_count: 88, created_at: '2026-12-06T10:00:00Z' }],
        }),
        updateTrainingConfig: async (payload: unknown) => {
          apiCalls.push({ name: 'updateConfig', payload })
          return { success: true, data: { teacher_model_id: 'teacher-1', reranker_active_version: 'v1', stats: {} } }
        },
        triggerTrainingSynthesis: async (payload: unknown) => {
          apiCalls.push({ name: 'synthesize', payload })
          return { success: true, data: { queued_clauses: 42 } }
        },
        createTrainingExport: async () => {
          apiCalls.push({ name: 'createExport' })
          return { success: true, data: { id: 'exp-2', sample_count: 100, created_at: '2026-12-06T11:00:00Z' } }
        },
        downloadTrainingExport: async () => new Blob(['zip']),
      },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component, {
    config: {
      teacher_model_id: 'teacher-1',
      reranker_active_version: 'reranker-v20261201',
      reranker_candidate_version: null,
      stats: {
        total_samples: 120,
        active_samples: 100,
        rejected_samples: 20,
        synthetic_samples: 85,
        correction_samples: 15,
        golden_count: 40,
        trap_count: 12,
      },
    },
    availableModels: [],
  })
  registerCommonStubs(app)
  const root = createHostElement('root')
  app.mount(root)
  t.after(() => app.unmount())
  await flush()

  const text = hostTextOf(root)
  assert.ok(text.includes('reranker-v20261201'))
  assert.ok(text.includes('黄金集（Golden Dataset）严格保留在本地，永不导出'))
  assert.ok(text.includes('exp-1'))

  const synthBtn = allHostElements(root).find((el) => el.tag === 'button' && hostTextOf(el).includes('触发合成造数'))
  assert.ok(synthBtn)
  synthBtn.props.onClick()
  await flush()

  const exportBtn = allHostElements(root).find((el) => el.tag === 'button' && hostTextOf(el).includes('导出训练包'))
  assert.ok(exportBtn)
  exportBtn.props.onClick()
  await flush()

  assert.deepEqual(apiCalls, [
    { name: 'synthesize', payload: { max_clauses: 100 } },
    { name: 'createExport' },
  ])
})

test('ModelVersionsTab gates activation strictly on gate_passed and renders Gatekeeper Eval Report', async (t) => {
  const apiCalls: string[] = []
  const passedModel = {
    id: 'mv-pass',
    model_role: 'reranker',
    version: 'reranker-v2',
    sha256: 'a'.repeat(64),
    state: 'uploaded',
    eval_report: {
      active_version: 'reranker-v1',
      candidate_version: 'reranker-v2',
      active_mrr10: 0.72,
      candidate_mrr10: 0.84,
      active_recall5: 0.81,
      candidate_recall5: 0.91,
      total_items: 40,
      trap_total: 10,
      trap_regressions: 0,
      gate_passed: true,
      failure_reasons: [],
      evaluated_at: '2026-12-06T12:00:00Z',
    },
    created_at: '2026-12-06T11:00:00Z',
  }
  const blockedModel = {
    id: 'mv-fail',
    model_role: 'reranker',
    version: 'reranker-v3-bad',
    sha256: 'b'.repeat(64),
    state: 'rejected',
    eval_report: {
      active_version: 'reranker-v1',
      candidate_version: 'reranker-v3-bad',
      active_mrr10: 0.72,
      candidate_mrr10: 0.65,
      active_recall5: 0.81,
      candidate_recall5: 0.74,
      total_items: 40,
      trap_total: 10,
      trap_regressions: 2,
      gate_passed: false,
      failure_reasons: ['Trap regression on 2 queries'],
      evaluated_at: '2026-12-06T12:30:00Z',
    },
    created_at: '2026-12-06T12:15:00Z',
  }
  const retiredModel = {
    id: 'mv-old',
    model_role: 'reranker',
    version: 'reranker-v0',
    sha256: 'c'.repeat(64),
    state: 'retired',
    eval_report: null,
    created_at: '2026-11-01T10:00:00Z',
  }

  const component = loadSfcView(new URL('./ModelVersionsTab.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'tdesign-vue-next': { MessagePlugin: { error() {}, success() {}, warning() {} } },
      '@/api/training': {
        listModelVersions: async () => ({ success: true, data: [passedModel, blockedModel, retiredModel] }),
        uploadModelVersion: async () => ({ success: true, data: passedModel }),
        evaluateModelVersion: async (id: string) => {
          apiCalls.push(`evaluate:${id}`)
          return { success: true, data: passedModel }
        },
        activateModelVersion: async (id: string) => {
          apiCalls.push(`activate:${id}`)
          return { success: true, data: { ...passedModel, state: 'active' } }
        },
        rollbackModelVersion: async (id: string) => {
          apiCalls.push(`rollback:${id}`)
          return { success: true, data: { ...retiredModel, state: 'active' } }
        },
      },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component, { exportsList: [] })
  registerCommonStubs(app)
  const root = createHostElement('root')
  app.mount(root)
  t.after(() => app.unmount())
  await flush()

  const text = hostTextOf(root)
  assert.ok(text.includes('陷阱题零回退（0 / 10）'))
  assert.ok(text.includes('0.7200'))
  assert.ok(text.includes('0.8400'))
  assert.ok(text.includes('+0.1200'))

  // Activate buttons: first (mv-pass) enabled, second (mv-fail) disabled!
  const activateButtons = allHostElements(root).filter(
    (el) => el.tag === 'button' && hostTextOf(el).trim() === '热切换上线',
  )
  assert.equal(activateButtons.length, 2)
  assert.equal(Boolean(activateButtons[0]!.props.disabled), false)
  assert.equal(Boolean(activateButtons[1]!.props.disabled), true)

  // Rollback button only appears for retired model
  const rollbackButtons = allHostElements(root).filter(
    (el) => el.tag === 'button' && hostTextOf(el).trim() === '回滚',
  )
  assert.equal(rollbackButtons.length, 1)

  // Trigger popconfirm activate & rollback handlers
  const popconfirms = allHostElements(root).filter((el) => el.props.class === 'stub-popconfirm')
  assert.equal(popconfirms.length, 3)
  popconfirms[0]!.props.onConfirm()
  await flush()
  await flush()
  const refreshedPopconfirms = allHostElements(root).filter((el) => el.props.class === 'stub-popconfirm')
  assert.equal(refreshedPopconfirms.length, 3)
  refreshedPopconfirms[2]!.props.onConfirm()
  await flush()
  await flush()

  assert.deepEqual(apiCalls, ['activate:mv-pass', 'rollback:mv-old'])
})

test('ModelVersionsTab skips browser arrayBuffer SHA-256 hashing above 128 MiB and renders inline hint', async (t) => {
  const component = loadSfcView(new URL('./ModelVersionsTab.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'tdesign-vue-next': { MessagePlugin: { error() {}, success() {}, warning() {} } },
      '@/api/training': {
        listModelVersions: async () => ({ success: true, data: [] }),
        uploadModelVersion: async () => ({ success: true, data: {} }),
        evaluateModelVersion: async () => ({ success: true, data: {} }),
        activateModelVersion: async () => ({ success: true, data: {} }),
        rollbackModelVersion: async () => ({ success: true, data: {} }),
      },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component, { exportsList: [] })
  registerCommonStubs(app)
  const root = createHostElement('root')
  app.mount(root)
  t.after(() => app.unmount())
  await flush()

  const fileInput = allHostElements(root).find((el) => el.tag === 'input' && el.props.type === 'file')
  assert.ok(fileInput, 'expected file input element')

  let arrayBufferCalls = 0
  const hugeFile = {
    name: 'weights.tar.gz',
    size: 128 * 1024 * 1024 + 1,
    arrayBuffer: async () => {
      arrayBufferCalls++
      throw new Error('should not read large file into RAM')
    },
  }
  await fileInput.props.onChange({ target: { files: [hugeFile] } })
  await flush()

  assert.equal(arrayBufferCalls, 0)
  assert.ok(hostTextOf(root).includes('weights.tar.gz.sha256'))
})
