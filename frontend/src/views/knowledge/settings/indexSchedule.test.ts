import assert from 'node:assert/strict'
import test from 'node:test'

import {
  INDEX_CRON_PRESETS,
  normalizeIndexScheduleMode,
  validateIndexCronExpr,
} from './indexSchedule.ts'

test('normalizeIndexScheduleMode defaults to realtime and preserves cron', () => {
  assert.equal(normalizeIndexScheduleMode(undefined), 'realtime')
  assert.equal(normalizeIndexScheduleMode(''), 'realtime')
  assert.equal(normalizeIndexScheduleMode('realtime'), 'realtime')
  assert.equal(normalizeIndexScheduleMode('CRON'), 'cron')
  assert.equal(normalizeIndexScheduleMode('unknown'), 'realtime')
})

test('validateIndexCronExpr accepts valid 5-field, 6-field, and descriptor expressions', () => {
  assert.deepEqual(validateIndexCronExpr('realtime', ''), { valid: true })
  for (const expr of ['0 2 * * *', '*/15 * * * *', '0 0 2 * * 1-5', '0 0 2 * * *', '@daily', '@hourly', '@every 30m']) {
    assert.deepEqual(validateIndexCronExpr('cron', expr), { valid: true }, `expected ${expr} to be valid`)
  }
  for (const preset of INDEX_CRON_PRESETS) {
    assert.deepEqual(validateIndexCronExpr('cron', preset.expr), { valid: true }, `preset ${preset.key} must be valid`)
  }
})

test('validateIndexCronExpr rejects missing or malformed cron expressions in cron mode', () => {
  assert.deepEqual(validateIndexCronExpr('cron', ''), { valid: false, reason: 'required' })
  assert.deepEqual(validateIndexCronExpr('cron', '   '), { valid: false, reason: 'required' })
  for (const bad of ['not-a-cron', '* * *', '* * * * * * *', '60 2 * * *', '0 25 * * *', '@whenever']) {
    assert.deepEqual(validateIndexCronExpr('cron', bad), { valid: false, reason: 'invalid' }, `expected ${bad} to be invalid`)
  }
})
