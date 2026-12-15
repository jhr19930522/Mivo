<template>
  <div class="reporting-basis-result" data-testid="reporting-basis-result">
    <!-- Multi-bank ambiguity prompt state -->
    <div
      v-if="data.need_bank_choice"
      class="bank-choice-card"
      data-testid="reporting-basis-bank-choice"
    >
      <div class="bank-choice-card__head">
        <t-icon name="help-circle" size="16px" />
        <span>{{ $t('basis.toolResult.needBankChoiceTitle') }}</span>
      </div>
      <p class="bank-choice-card__desc">
        {{ data.message || $t('basis.toolResult.needBankChoiceDesc') }}
      </p>
      <div v-if="normalizedBankChoices.length" class="bank-choice-chips">
        <span
          v-for="(choice, idx) in normalizedBankChoices"
          :key="`${choice.alias}-${idx}`"
          class="choice-chip"
        >
          {{ choice.label || choice.alias }}
        </span>
      </div>
    </div>

    <!-- Resolved Reporting Basis Card -->
    <div v-else class="result-card basis-card">
      <div class="basis-card__header">
        <div class="basis-card__title-row">
          <span class="basis-card__table-name">{{ tableName }}</span>
          <span v-if="tableCode" class="mono-pill">{{ tableCode }}</span>
          <span v-if="data.bank_alias" class="meta-pill is-brand">{{ data.bank_alias }}</span>
        </div>

        <div class="basis-card__meta-row">
          <span v-if="regulationVersionLabel" class="meta-pill">
            {{ $t('basis.toolResult.regulationVersion', { version: regulationVersionLabel }) }}
          </span>
          <span v-if="data.bank_basis?.version_no" class="meta-pill is-success">
            {{ $t('basis.toolResult.bankBasisVersion', { version: data.bank_basis.version_no }) }}
          </span>
          <span v-if="effectiveRange" class="meta-pill">
            {{ $t('basis.toolResult.effectiveRange', { range: effectiveRange }) }}
          </span>
          <span v-else-if="resolvedPeriod" class="meta-pill">
            {{ $t('basis.toolResult.reportingPeriod', { period: resolvedPeriod }) }}
          </span>
          <span v-if="resolvedVersion?.pending_verification" class="meta-pill is-warn">
            {{ $t('basis.matrix.pendingVerificationBadge') }}
          </span>
        </div>
      </div>

      <div v-if="data.effective_period_note" class="basis-period-note" data-testid="reporting-basis-period-note">
        {{ data.effective_period_note }}
      </div>

      <div v-if="data.standard_readable === false || data.standard_basis_redacted === true" class="redacted-note">
        <t-icon name="lock-on" size="13px" />
        <span>{{ $t('basis.drawer.standardRedactedNotice') }}</span>
      </div>

      <div v-if="collectionScope" class="basis-scope-box">
        <span class="scope-label">{{ $t('basis.toolResult.collectionScopeLabel') }}:</span>
        <span>{{ collectionScope }}</span>
      </div>

      <!-- Segments & Mappings Table -->
      <div v-if="flatMappingRows.length > 0" class="basis-section">
        <div class="section-title">
          {{ $t('basis.toolResult.mappingsTitle', { count: flatMappingRows.length }) }}
        </div>
        <div class="basis-table-wrap">
          <table class="basis-table" data-testid="reporting-basis-mappings-table">
            <thead>
              <tr>
                <th>{{ $t('basis.toolResult.colSegment') }}</th>
                <th>{{ $t('basis.toolResult.colItem') }}</th>
                <th>{{ $t('basis.toolResult.colMethod') }}</th>
                <th>{{ $t('basis.toolResult.colSource') }}</th>
                <th>{{ $t('basis.toolResult.colRule') }}</th>
                <th>{{ $t('basis.toolResult.colSatisfaction') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, idx) in flatMappingRows" :key="idx">
                <td>{{ row.segment_name || '-' }}</td>
                <td>
                  <div class="cell-item">
                    <span class="cell-item__name">{{ row.item_name || row.item_code || '-' }}</span>
                    <span v-if="row.item_code && row.item_name" class="cell-item__code">
                      {{ row.item_code }}
                    </span>
                  </div>
                </td>
                <td>
                  <span class="mono-pill">
                    {{ $t(resolveMappingMethodLabelKey(row.mapping_method)) }}
                  </span>
                </td>
                <td>
                  {{
                    [row.source_system, row.screen, row.screen_field].filter(Boolean).join(' / ') ||
                    '-'
                  }}
                </td>
                <td class="cell-rule">
                  {{ row.expression || row.business_rule || row.measure || '-' }}
                </td>
                <td>
                  <span
                    class="sat-badge"
                    :class="`is-${resolveSatisfactionTone(row.satisfaction).tone}`"
                  >
                    {{ $t(resolveSatisfactionTone(row.satisfaction).labelKey) }}
                  </span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Standard Items fallback when no bank segments/mappings -->
      <div v-else-if="resolvedItems.length > 0" class="basis-section">
        <div class="section-title">
          {{ $t('basis.toolResult.standardItemsTitle', { count: resolvedItems.length }) }}
        </div>
        <div class="basis-table-wrap">
          <table class="basis-table">
            <thead>
              <tr>
                <th>{{ $t('basis.matrix.colCode') }}</th>
                <th>{{ $t('basis.matrix.colName') }}</th>
                <th>{{ $t('basis.matrix.colFormat') }}</th>
                <th>{{ $t('basis.matrix.colDefinition') }}</th>
                <th>{{ $t('basis.matrix.colFillingRule') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(it, idx) in resolvedItems" :key="it.id || idx">
                <td><code>{{ it.code || '-' }}</code></td>
                <td>{{ it.name }}</td>
                <td><code>{{ it.data_format || '-' }}</code></td>
                <td class="cell-rule">{{ it.definition || '-' }}</td>
                <td class="cell-rule">{{ it.filling_rule || '-' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Cross-system Correspondences -->
      <div
        v-if="data.correspondences && data.correspondences.length > 0"
        class="basis-section"
        data-testid="reporting-basis-correspondences"
      >
        <div class="section-title">
          {{ $t('basis.toolResult.correspondencesTitle', { count: data.correspondences.length }) }}
        </div>
        <ul class="corr-list">
          <li v-for="(corr, idx) in data.correspondences" :key="corr.id || idx" class="corr-row">
            <span
              class="corr-badge"
              :class="corr.relation === 'identical' ? 'is-identical' : 'is-differs'"
            >
              {{
                corr.relation === 'identical'
                  ? $t('basis.drawer.relationIdentical')
                  : $t('basis.drawer.relationDiffers')
              }}
            </span>
            <span class="corr-pair">
              {{ corr.from_item_name || corr.from_item_code || corr.from_item_id || '' }}
              <template
                v-if="
                  corr.to_item_name ||
                  corr.to_item_code ||
                  corr.to_system ||
                  corr.to_version_label ||
                  corr.to_item_id
                "
              >
                ↔
                {{
                  [
                    corr.to_version_label || [corr.to_system, corr.to_version].filter(Boolean).join(' · '),
                    corr.to_item_name || corr.to_item_code || corr.to_item_id,
                  ]
                    .filter(Boolean)
                    .join(' · ')
                }}
              </template>
            </span>
            <span v-if="corr.diff_note" class="corr-note">{{ corr.diff_note }}</span>
          </li>
        </ul>
      </div>

      <!-- Source Anchors -->
      <div
        v-if="collectedAnchors.length > 0"
        class="basis-section"
        data-testid="reporting-basis-anchors"
      >
        <div class="section-title">{{ $t('basis.toolResult.sourceAnchorsTitle') }}</div>
        <div class="anchor-list">
          <span v-for="(anchor, idx) in collectedAnchors" :key="idx" class="anchor-chip">
            <t-icon name="link" size="12px" />
            <span>{{ formatAnchor(anchor) }}</span>
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  ReportingBasisBankChoice,
  ReportingBasisData,
  ReportingBasisMappingRow,
  ReportingBasisSourceAnchor,
} from '@/types/tool-results'
import {
  formatBasisDate,
  formatBasisEffectiveRange,
  resolveMappingMethodLabelKey,
  resolveSatisfactionTone,
} from '../../../knowledge/basis/basisState'

const props = defineProps<{
  data: ReportingBasisData
}>()

const { t } = useI18n()

const resolvedVersion = computed(() => props.data?.system_version ?? props.data?.version ?? null)
const resolvedItems = computed(
  () => props.data?.items ?? props.data?.standard_basis?.items ?? [],
)
const collectionScope = computed(
  () => props.data?.table?.collection_scope || props.data?.standard_basis?.collection_scope || '',
)
const tableName = computed(
  () => props.data?.table?.name || props.data?.table_name || t('basis.toolResult.unknownTable'),
)
const tableCode = computed(() => props.data?.table?.code || props.data?.table_code || '')
const regulationVersionLabel = computed(
  () => resolvedVersion.value?.version_label || props.data?.regulation_version || '',
)
const resolvedPeriod = computed(
  () => formatBasisDate(props.data?.resolved_period || props.data?.period),
)
const effectiveRange = computed(() =>
  formatBasisEffectiveRange(
    props.data?.bank_basis?.effective_from,
    props.data?.bank_basis?.effective_to,
    t('basis.workspace.presentLabel'),
  ),
)

const normalizedBankChoices = computed<ReportingBasisBankChoice[]>(() => {
  const raw = props.data?.bank_choices ?? props.data?.banks ?? []
  return raw
    .map((entry) =>
      typeof entry === 'string'
        ? { alias: entry, label: entry }
        : {
            alias: entry.alias,
            knowledge_base_id: entry.knowledge_base_id,
            label: entry.label || entry.alias,
          },
    )
    .filter((item) => Boolean(item.alias || item.label))
})

const flatMappingRows = computed<ReportingBasisMappingRow[]>(() => {
  const rows: ReportingBasisMappingRow[] = []
  const segments = props.data?.segments ?? []
  const itemsById = new Map(
    resolvedItems.value.filter((it) => it.id).map((it) => [it.id!, it]),
  )
  const segmentsById = new Map(segments.filter((s) => s.id).map((s) => [s.id!, s]))

  let hasNested = false
  for (const seg of segments) {
    if (Array.isArray(seg.mappings) && seg.mappings.length > 0) {
      hasNested = true
      for (const m of seg.mappings) {
        const item = m.item_id ? itemsById.get(m.item_id) : undefined
        rows.push({
          ...m,
          segment_name: m.segment_name || seg.name,
          item_code: m.item_code || item?.code,
          item_name: m.item_name || item?.name,
        })
      }
    }
  }

  if (!hasNested && Array.isArray(props.data?.mappings)) {
    for (const m of props.data.mappings) {
      const seg = m.segment_id ? segmentsById.get(m.segment_id) : undefined
      const item = m.item_id ? itemsById.get(m.item_id) : undefined
      rows.push({
        ...m,
        segment_name: m.segment_name || seg?.name,
        item_code: m.item_code || item?.code,
        item_name: m.item_name || item?.name,
      })
    }
  }
  return rows
})

const collectedAnchors = computed<ReportingBasisSourceAnchor[]>(() => {
  const list: ReportingBasisSourceAnchor[] = []
  const seen = new Set<string>()
  const push = (anchor?: ReportingBasisSourceAnchor | null) => {
    if (!anchor) return
    if (!anchor.knowledge_id && !anchor.clause_key && !anchor.clause_id && !anchor.sheet) return
    const key = `${anchor.knowledge_id ?? ''}|${anchor.clause_key ?? ''}|${anchor.clause_id ?? ''}|${anchor.sheet ?? ''}|${anchor.row ?? ''}`
    if (seen.has(key)) return
    seen.add(key)
    list.push(anchor)
  }

  for (const a of props.data?.source_anchors ?? []) push(a)
  push(props.data?.table?.source_anchor)
  for (const it of resolvedItems.value) push(it.source_anchor)
  return list
})

const formatAnchor = (anchor: ReportingBasisSourceAnchor): string => {
  if (anchor.label) return anchor.label
  const clauseRef = anchor.clause_key || anchor.clause_id
  if (clauseRef) return t('basis.drawer.anchorClause', { clause: clauseRef })
  if (anchor.sheet && anchor.row) {
    return t('basis.drawer.anchorSheetRow', { sheet: anchor.sheet, row: anchor.row })
  }
  return anchor.sheet || anchor.knowledge_id || t('basis.drawer.anchorOpenSource')
}
</script>

<style lang="less" scoped>
@import './tool-results.less';

.reporting-basis-result {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.bank-choice-card {
  padding: 12px 14px;
  border: 1px solid var(--td-warning-color-3);
  border-radius: @card-radius;
  background: var(--td-warning-color-1);
  display: flex;
  flex-direction: column;
  gap: 8px;

  &__head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
    color: var(--td-warning-color-7);
  }

  &__desc {
    margin: 0;
    font-size: var(--app-text-xs);
    color: var(--td-text-color-secondary);
  }
}

.bank-choice-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.choice-chip {
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-warning-color-4);
  font-size: var(--app-text-xs);
  font-weight: 500;
}

.basis-card {
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;

  &__header {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  &__title-row,
  &__meta-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  &__table-name {
    font-size: var(--app-text-md);
    font-weight: 600;
  }
}

.mono-pill {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
}

.meta-pill {
  font-size: var(--app-text-xs);
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);

  &.is-brand {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
    font-weight: 500;
  }
  &.is-success {
    background: var(--td-success-color-1);
    color: var(--td-success-color-7);
  }
  &.is-warn {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
}

.basis-period-note {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.redacted-note {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 8px;
  border-radius: var(--app-radius-xs);
  background: var(--td-warning-color-1);
  color: var(--td-warning-color-7);
  font-size: var(--app-text-xs);
}

.basis-scope-box {
  padding: 6px 8px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  font-size: var(--app-text-xs);
  line-height: 1.5;

  .scope-label {
    font-weight: 600;
    margin-right: 4px;
    color: var(--td-text-color-secondary);
  }
}

.basis-section {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.section-title {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.basis-table-wrap {
  overflow-x: auto;
  border: 1px solid @card-border;
  border-radius: var(--app-radius-xs);
}

.basis-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-xs);

  th,
  td {
    padding: 6px 8px;
    text-align: left;
    border-bottom: 1px solid @card-border;
    vertical-align: top;
  }

  th {
    background: var(--td-bg-color-secondarycontainer);
    font-weight: 600;
    white-space: nowrap;
  }

  tbody tr:last-child td {
    border-bottom: none;
  }
}

.cell-item {
  display: flex;
  flex-direction: column;
  gap: 2px;

  &__name {
    font-weight: 500;
  }
  &__code {
    font-family: var(--app-font-family-mono);
    font-size: var(--app-text-xs);
    color: var(--td-text-color-placeholder);
  }
}

.cell-rule {
  max-width: 280px;
  white-space: pre-wrap;
  word-break: break-word;
}

.sat-badge {
  display: inline-flex;
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  white-space: nowrap;

  &.is-success {
    background: var(--td-success-color-1);
    color: var(--td-success-color-7);
  }
  &.is-warning {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
  &.is-danger {
    background: var(--td-error-color-1);
    color: var(--td-error-color-7);
  }
  &.is-neutral {
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-text-color-secondary);
  }
}

.corr-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.corr-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
}

.corr-badge {
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  font-weight: 500;

  &.is-identical {
    background: var(--td-success-color-1);
    color: var(--td-success-color-7);
  }
  &.is-differs {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
}

.corr-note {
  color: var(--td-text-color-secondary);
}

.anchor-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.anchor-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-1);
  color: var(--td-brand-color-7);
  font-size: var(--app-text-xs);
}
</style>
