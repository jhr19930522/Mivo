export type IndexScheduleMode = 'realtime' | 'cron'

export interface IndexScheduleConfig {
  mode: IndexScheduleMode
  cronExpr: string
}

export interface IndexCronPreset {
  key: 'daily02' | 'nightly23' | 'every2h' | 'weekday01'
  expr: string
}

export const DEFAULT_INDEX_SCHEDULE_MODE: IndexScheduleMode = 'realtime'

export const INDEX_CRON_PRESETS: readonly IndexCronPreset[] = [
  { key: 'daily02', expr: '0 2 * * *' },
  { key: 'nightly23', expr: '0 23 * * *' },
  { key: 'every2h', expr: '0 */2 * * *' },
  { key: 'weekday01', expr: '0 1 * * 1-5' },
] as const

export function normalizeIndexScheduleMode(value?: string | null): IndexScheduleMode {
  const normalized = String(value ?? '').trim().toLowerCase()
  return normalized === 'cron' ? 'cron' : 'realtime'
}

const VALID_DESCRIPTORS = new Set(['@yearly', '@annually', '@monthly', '@weekly', '@daily', '@midnight', '@hourly'])
const EVERY_DESCRIPTOR_RE = /^@every\s+(?:\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h))+$/i

function isValidCronField(field: string, min: number, max: number): boolean {
  if (!field) return false
  const parts = field.split(',')
  for (const rawPart of parts) {
    const part = rawPart.trim()
    if (!part) return false
    const stepSplit = part.split('/')
    if (stepSplit.length > 2) return false
    const [rangePart, stepPart] = stepSplit
    if (stepPart !== undefined) {
      if (!/^\d+$/.test(stepPart)) return false
      const step = Number(stepPart)
      if (!Number.isInteger(step) || step <= 0) return false
    }
    if (rangePart === '*') continue
    const rangeSplit = rangePart.split('-')
    if (rangeSplit.length > 2) return false
    if (rangeSplit.length === 1) {
      if (!/^\d+$/.test(rangeSplit[0])) return false
      const v = Number(rangeSplit[0])
      if (v < min || v > max) return false
    } else {
      if (!/^\d+$/.test(rangeSplit[0]) || !/^\d+$/.test(rangeSplit[1])) return false
      const start = Number(rangeSplit[0])
      const end = Number(rangeSplit[1])
      if (start < min || end > max || start > end) return false
    }
  }
  return true
}

export function validateIndexCronExpr(
  mode: IndexScheduleMode,
  cronExpr: string,
): { valid: true } | { valid: false; reason: 'required' | 'invalid' } {
  const trimmed = String(cronExpr ?? '').trim()
  if (mode !== 'cron') {
    if (!trimmed) return { valid: true }
  } else if (!trimmed) {
    return { valid: false, reason: 'required' }
  }

  const lower = trimmed.toLowerCase()
  if (VALID_DESCRIPTORS.has(lower) || EVERY_DESCRIPTOR_RE.test(trimmed)) {
    return { valid: true }
  }

  const fields = trimmed.split(/\s+/)
  if (fields.length === 5) {
    const [min, hour, dom, month, dow] = fields
    const ok =
      isValidCronField(min, 0, 59) &&
      isValidCronField(hour, 0, 23) &&
      isValidCronField(dom, 1, 31) &&
      isValidCronField(month, 1, 12) &&
      isValidCronField(dow, 0, 7)
    return ok ? { valid: true } : { valid: false, reason: 'invalid' }
  }

  if (fields.length === 6) {
    const [sec, min, hour, dom, month, dow] = fields
    const ok =
      isValidCronField(sec, 0, 59) &&
      isValidCronField(min, 0, 59) &&
      isValidCronField(hour, 0, 23) &&
      isValidCronField(dom, 1, 31) &&
      isValidCronField(month, 1, 12) &&
      isValidCronField(dow, 0, 7)
    return ok ? { valid: true } : { valid: false, reason: 'invalid' }
  }

  return { valid: false, reason: 'invalid' }
}
