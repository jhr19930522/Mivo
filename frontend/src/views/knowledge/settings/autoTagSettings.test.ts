import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

import {
  createDefaultAutoTagConfig,
  didEnableAutoTagBackfill,
  documentTagsChanged,
  shouldPromptAutoTagCompliance,
} from './autoTagSettings'

test('createDefaultAutoTagConfig defaults OFF with non-destructive union merge', () => {
  const cfg = createDefaultAutoTagConfig()
  assert.equal(cfg.enabled, false)
  assert.equal(cfg.skipIfTagged, false)
  assert.equal(cfg.maxTags, 3)
  assert.equal(cfg.modelId, '')
})

test('shouldPromptAutoTagCompliance and didEnableAutoTagBackfill fire only on OFF -> ON transition', () => {
  assert.equal(shouldPromptAutoTagCompliance(false, true), true)
  assert.equal(shouldPromptAutoTagCompliance(true, true), false)
  assert.equal(shouldPromptAutoTagCompliance(true, false), false)
  assert.equal(shouldPromptAutoTagCompliance(false, false), false)

  assert.equal(didEnableAutoTagBackfill(false, true), true)
  assert.equal(didEnableAutoTagBackfill(true, true), false)
  assert.equal(didEnableAutoTagBackfill(true, false), false)
})

test('documentTagsChanged detects newly attached AI tags without manual reload', () => {
  assert.equal(
    documentTagsChanged(
      [{ id: 't1', name: 'Manual', source: 'manual' }],
      [
        { id: 't1', name: 'Manual', source: 'manual' },
        { id: 't2', name: 'Architecture', source: 'ai' },
      ],
    ),
    true,
  )
  assert.equal(
    documentTagsChanged(
      [{ id: 't1', name: 'Manual', source: 'manual' }],
      [{ id: 't1', name: 'Manual', source: 'manual' }],
    ),
    false,
  )
})

test('KBAdvancedSettings intercepts OFF -> ON toggle with compliance confirmation notice', async (t) => {
  const f = fixture(t)
  const emitted: any[] = []
  const comp = f.component(
    new URL('./KBAdvancedSettings.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (k: string) => k }) },
      '@/components/ModelSelector.vue': { default: { name: 'ModelSelector', template: '<div />' } },
      '@/config/mivoMode': { isWorkbenchOnlyMode: () => true },
    },
    {
      autoTag: { enabled: false, modelId: '', maxTags: 3, skipIfTagged: false },
      'onUpdate:autoTag': (val: any) => emitted.push(val),
    },
  )
  await flush()

  // Attempt to toggle OFF -> ON -> compliance notice dialog opens, enabled stays false until confirmed
  comp.vm.handleAutoTagToggle(true)
  await flush()
  assert.equal(comp.vm.autoTagComplianceVisible, true)
  assert.equal(comp.vm.localAutoTag.enabled, false)
  assert.equal(emitted.length, 0)

  // Cancel leaves it OFF
  comp.vm.cancelAutoTagEnable()
  await flush()
  assert.equal(comp.vm.autoTagComplianceVisible, false)
  assert.equal(comp.vm.localAutoTag.enabled, false)
  assert.equal(emitted.length, 0)

  // Toggle OFF -> ON again and Confirm -> flips ON and emits update:autoTag
  comp.vm.handleAutoTagToggle(true)
  await flush()
  comp.vm.confirmAutoTagEnable()
  await flush()
  assert.equal(comp.vm.autoTagComplianceVisible, false)
  assert.equal(comp.vm.localAutoTag.enabled, true)
  assert.equal(emitted.length, 1)
  assert.equal(emitted[0].enabled, true)
  assert.equal(emitted[0].skipIfTagged, false)

  // Toggle ON -> OFF -> immediately disables without compliance dialog
  comp.vm.handleAutoTagToggle(false)
  await flush()
  assert.equal(comp.vm.autoTagComplianceVisible, false)
  assert.equal(comp.vm.localAutoTag.enabled, false)
  assert.equal(emitted.length, 2)
  assert.equal(emitted[1].enabled, false)
})
