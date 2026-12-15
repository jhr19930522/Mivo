<template>
  <div class="basis-matrix" data-testid="basis-matrix">
    <div v-if="!standardReadable" class="basis-matrix__redacted" data-testid="basis-matrix-redacted">
      <t-icon name="lock-on" size="14px" />
      <span>{{ $t('basis.matrix.standardRedactedNotice') }}</span>
    </div>

    <div class="basis-matrix__summary" data-testid="basis-matrix-summary">
      <span class="summary-chip">
        {{ $t('basis.matrix.itemCount', { count: built.summary.totalItems }) }}
      </span>
      <span v-if="segments.length > 0" class="summary-chip">
        {{ $t('basis.matrix.segmentCount', { count: built.summary.totalSegments }) }}
      </span>
      <template v-if="segments.length > 0">
        <span class="summary-chip summary-chip--success">
          <span class="sat-dot is-success" />
          {{ $t('basis.satisfaction.full') }}: {{ built.summary.full }}
        </span>
        <span class="summary-chip summary-chip--warning">
          <span class="sat-dot is-warning" />
          {{ $t('basis.satisfaction.partial') }}: {{ built.summary.partial }}
        </span>
        <span class="summary-chip summary-chip--danger">
          <span class="sat-dot is-danger" />
          {{ $t('basis.satisfaction.none') }}: {{ built.summary.none }}
        </span>
        <span class="summary-chip summary-chip--neutral">
          <span class="sat-dot is-neutral" />
          {{ $t('basis.satisfaction.pending') }}: {{ built.summary.pending }}
        </span>
        <span
          v-if="built.summary.openQuestions > 0"
          class="summary-chip summary-chip--question"
          data-testid="basis-matrix-open-questions"
        >
          <t-icon name="help-circle" size="13px" />
          {{ $t('basis.matrix.openQuestionCount', { count: built.summary.openQuestions }) }}
        </span>
      </template>
    </div>

    <div v-if="loading && !items.length" class="basis-matrix__state">
      <t-loading size="small" />
      <span>{{ $t('basis.matrix.loading') }}</span>
    </div>

    <div v-else-if="!items.length" class="basis-matrix__empty" data-testid="basis-matrix-empty">
      <span>{{ $t('basis.matrix.emptyItems') }}</span>
    </div>

    <div v-else class="basis-matrix__scroll">
      <div class="basis-matrix__table" :style="{ minWidth: `${totalTableWidth}px` }">
        <!-- Sticky Header Row -->
        <div class="basis-matrix__header" role="row">
          <div class="basis-matrix__sticky-cols basis-matrix__sticky-cols--header">
            <div class="col-code">{{ $t('basis.matrix.colCode') }}</div>
            <div class="col-name">{{ $t('basis.matrix.colName') }}</div>
            <div class="col-format">{{ $t('basis.matrix.colFormat') }}</div>
          </div>

          <template v-if="segments.length > 0">
            <div
              v-for="segment in segments"
              :key="segment.id"
              class="basis-matrix__seg-header"
              :data-segment-header-id="segment.id"
            >
              <div class="seg-header__top">
                <span class="seg-header__name" :title="segment.name">{{ segment.name }}</span>
                <button
                  v-if="editable"
                  type="button"
                  class="seg-header__edit-btn"
                  :title="$t('basis.matrix.editSegment')"
                  :data-edit-segment-id="segment.id"
                  @click.stop="emit('edit-segment', segment)"
                >
                  <t-icon name="edit" size="13px" />
                </button>
              </div>
              <div
                v-if="segment.collection_scope || segment.source_systems"
                class="seg-header__sub"
                :title="segment.collection_scope || segment.source_systems"
              >
                {{ segment.collection_scope || segment.source_systems }}
              </div>
            </div>

            <div v-if="editable" class="basis-matrix__add-seg-col">
              <button
                type="button"
                class="add-seg-btn"
                data-testid="basis-matrix-add-segment"
                @click="emit('add-segment')"
              >
                <t-icon name="add" size="14px" />
                <span>{{ $t('basis.matrix.addSegment') }}</span>
              </button>
            </div>
          </template>

          <template v-else>
            <div class="basis-matrix__std-col basis-matrix__std-col--def">
              {{ $t('basis.matrix.colDefinition') }}
            </div>
            <div class="basis-matrix__std-col basis-matrix__std-col--rule">
              {{ $t('basis.matrix.colFillingRule') }}
            </div>
            <div class="basis-matrix__std-col basis-matrix__std-col--codes">
              {{ $t('basis.matrix.colCodeValues') }}
            </div>
          </template>
        </div>

        <!-- Virtualized Rows -->
        <RecycleScroller
          class="basis-matrix__scroller"
          :items="built.rows"
          :item-size="ROW_HEIGHT"
          key-field="id"
          :buffer="240"
        >
          <template #default="{ item: row }">
            <div
              class="basis-matrix__row"
              :data-item-row-id="row.id"
              role="row"
            >
              <div
                class="basis-matrix__sticky-cols basis-matrix__sticky-cols--row"
                :class="{ 'is-clickable': true }"
                @click="emit('select-item', row.item)"
              >
                <div class="col-code" :title="row.item.code || ''">
                  <span class="mono-code">{{ row.item.code || '-' }}</span>
                </div>
                <div class="col-name" :title="row.item.name">
                  <span class="item-name-text">{{ row.item.name }}</span>
                  <span
                    v-if="row.item.is_formula"
                    class="item-mini-tag is-formula"
                  >
                    {{ $t('basis.matrix.formulaBadge') }}
                  </span>
                  <span
                    v-if="row.item.pending_verification"
                    class="item-mini-tag is-pending"
                  >
                    {{ $t('basis.matrix.pendingVerificationBadge') }}
                  </span>
                </div>
                <div class="col-format" :title="row.item.data_format || ''">
                  <span class="mono-format">{{ row.item.data_format || '-' }}</span>
                </div>
              </div>

              <template v-if="segments.length > 0">
                <button
                  v-for="segment in segments"
                  :key="segment.id"
                  type="button"
                  class="basis-matrix__cell"
                  :class="cellClasses(row.item.id, segment.id, row.cellsBySegmentId[segment.id])"
                  data-testid="basis-matrix-cell"
                  :data-item-id="row.item.id"
                  :data-segment-id="segment.id"
                  :data-has-open-question="
                    row.cellsBySegmentId[segment.id]?.open_question?.trim() ? 'true' : 'false'
                  "
                  @click="handleCellClick(row.item, segment, row.cellsBySegmentId[segment.id] ?? null)"
                >
                  <template v-if="row.cellsBySegmentId[segment.id]">
                    <div class="cell-top">
                      <span
                        class="sat-dot"
                        :class="`is-${resolveSatisfactionTone(row.cellsBySegmentId[segment.id]?.satisfaction).tone}`"
                        :title="$t(resolveSatisfactionTone(row.cellsBySegmentId[segment.id]?.satisfaction).labelKey)"
                      />
                      <span class="method-pill">
                        {{ $t(resolveMappingMethodLabelKey(row.cellsBySegmentId[segment.id]?.mapping_method)) }}
                      </span>
                      <span
                        v-if="row.cellsBySegmentId[segment.id]?.open_question?.trim()"
                        class="question-indicator"
                        :title="row.cellsBySegmentId[segment.id]?.open_question"
                      >
                        <t-icon name="help-circle" size="12px" />
                      </span>
                    </div>
                    <div class="cell-preview" :title="cellPreviewText(row.cellsBySegmentId[segment.id])">
                      {{ cellPreviewText(row.cellsBySegmentId[segment.id]) || $t('basis.matrix.mappedNoSummary') }}
                    </div>
                  </template>
                  <span v-else class="cell-empty">
                    {{ editable ? $t('basis.matrix.clickToEdit') : $t('basis.matrix.unmappedCell') }}
                  </span>
                </button>

                <div v-if="editable" class="basis-matrix__add-seg-spacer" />
              </template>

              <template v-else>
                <div
                  class="basis-matrix__std-col basis-matrix__std-col--def"
                  :title="row.item.definition || ''"
                  @click="emit('select-item', row.item)"
                >
                  {{ standardReadable ? (row.item.definition || '-') : $t('basis.matrix.redactedShort') }}
                </div>
                <div
                  class="basis-matrix__std-col basis-matrix__std-col--rule"
                  :title="row.item.filling_rule || ''"
                  @click="emit('select-item', row.item)"
                >
                  {{ standardReadable ? (row.item.filling_rule || '-') : $t('basis.matrix.redactedShort') }}
                </div>
                <div
                  class="basis-matrix__std-col basis-matrix__std-col--codes"
                  :title="row.item.code_values || ''"
                  @click="emit('select-item', row.item)"
                >
                  {{ standardReadable ? (row.item.code_values || '-') : $t('basis.matrix.redactedShort') }}
                </div>
              </template>
            </div>
          </template>
        </RecycleScroller>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { RecycleScroller } from 'vue-virtual-scroller'
import type { BasisSegment, ItemMapping, ReportingItem } from '../../../api/basis'
import {
  buildBasisMatrixRows,
  resolveMappingMethodLabelKey,
  resolveSatisfactionTone,
} from './basisState'

const ROW_HEIGHT = 56
const STICKY_LEFT_WIDTH = 340
const SEGMENT_COL_WIDTH = 216
const ADD_SEG_COL_WIDTH = 128
const STANDARD_ONLY_EXTRA_WIDTH = 660

const props = withDefaults(
  defineProps<{
    items: ReportingItem[]
    segments: BasisSegment[]
    mappings: ItemMapping[]
    standardReadable?: boolean
    editable?: boolean
    selectedCell?: { itemId: string; segmentId?: string | null } | null
    loading?: boolean
  }>(),
  {
    items: () => [],
    segments: () => [],
    mappings: () => [],
    standardReadable: true,
    editable: false,
    selectedCell: null,
    loading: false,
  },
)

const emit = defineEmits<{
  'select-cell': [payload: { item: ReportingItem; segment: BasisSegment | null; mapping: ItemMapping | null }]
  'select-item': [item: ReportingItem]
  'edit-segment': [segment: BasisSegment]
  'add-segment': []
}>()

const built = computed(() => buildBasisMatrixRows(props.items, props.segments, props.mappings))

const totalTableWidth = computed(() => {
  if (props.segments.length === 0) {
    return STICKY_LEFT_WIDTH + STANDARD_ONLY_EXTRA_WIDTH
  }
  const addWidth = props.editable ? ADD_SEG_COL_WIDTH : 0
  return STICKY_LEFT_WIDTH + props.segments.length * SEGMENT_COL_WIDTH + addWidth
})

const cellPreviewText = (mapping?: ItemMapping): string => {
  if (!mapping) return ''
  const parts = [
    mapping.source_system?.trim(),
    mapping.screen_field?.trim() || mapping.screen?.trim(),
    mapping.expression?.trim() || mapping.business_rule?.trim(),
  ].filter(Boolean)
  return parts.join(' · ')
}

const cellClasses = (itemId: string, segmentId: string, mapping?: ItemMapping) => {
  const isSelected =
    props.selectedCell?.itemId === itemId && props.selectedCell?.segmentId === segmentId
  const tone = resolveSatisfactionTone(mapping?.satisfaction).tone
  return {
    'is-selected': isSelected,
    'is-empty': !mapping,
    'is-editable': props.editable,
    [`tone-${tone}`]: Boolean(mapping),
  }
}

const handleCellClick = (item: ReportingItem, segment: BasisSegment, mapping: ItemMapping | null) => {
  emit('select-cell', { item, segment, mapping })
}
</script>

<style scoped lang="less">
.basis-matrix {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  gap: 8px;
}

.basis-matrix__redacted {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 12px;
  border: 1px solid var(--td-warning-color-3);
  border-radius: var(--app-radius-sm);
  background: var(--td-warning-color-1);
  color: var(--td-warning-color-7);
  font-size: var(--app-text-xs);
}

.basis-matrix__summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  font-size: var(--app-text-xs);
}

.summary-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-variant-numeric: tabular-nums;

  &--question {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
    font-weight: 500;
  }
}

.sat-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
  background: var(--td-text-color-placeholder);

  &.is-success {
    background: var(--td-success-color);
  }
  &.is-warning {
    background: var(--td-warning-color);
  }
  &.is-danger {
    background: var(--td-error-color);
  }
  &.is-neutral {
    background: var(--td-text-color-placeholder);
  }
}

.basis-matrix__state,
.basis-matrix__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 48px 16px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-md);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.basis-matrix__scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
}

.basis-matrix__table {
  display: flex;
  flex-direction: column;
  min-height: 100%;
}

.basis-matrix__header {
  position: sticky;
  top: 0;
  z-index: 4;
  display: flex;
  align-items: stretch;
  min-height: 48px;
  background: var(--td-bg-color-secondarycontainer);
  border-bottom: 1px solid var(--td-component-border);
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.basis-matrix__scroller {
  flex: 1 1 auto;
  min-height: 240px;
}

.basis-matrix__row {
  display: flex;
  align-items: stretch;
  height: 56px;
  border-bottom: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);

  &:hover {
    background: var(--td-bg-color-container-hover);
  }
}

.basis-matrix__sticky-cols {
  position: sticky;
  left: 0;
  z-index: 2;
  display: grid;
  grid-template-columns: 96px 164px 80px;
  width: 340px;
  flex-shrink: 0;
  border-right: 1px solid var(--td-component-border);
  background: inherit;

  &--header {
    z-index: 5;
    background: var(--td-bg-color-secondarycontainer);
    align-items: center;
  }

  &--row {
    background: var(--td-bg-color-container);
    align-items: center;
    cursor: pointer;

    &:hover {
      background: var(--td-bg-color-container-hover);
    }
  }
}

.col-code,
.col-name,
.col-format {
  padding: 6px 8px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.col-name {
  display: flex;
  align-items: center;
  gap: 4px;
}

.item-name-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  font-weight: 500;
}

.mono-code,
.mono-format {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.item-mini-tag {
  flex-shrink: 0;
  padding: 1px 4px;
  border-radius: var(--app-radius-xs);
  font-size: var(--app-text-2xs);
  line-height: 1.3;

  &.is-formula {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
  }
  &.is-pending {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
}

.basis-matrix__seg-header {
  width: 216px;
  flex-shrink: 0;
  padding: 6px 10px;
  border-right: 1px solid var(--td-component-stroke);
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  min-width: 0;
}

.seg-header__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-width: 0;
}

.seg-header__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-xs);
  font-weight: 600;
}

.seg-header__sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-xs);
  font-weight: 400;
  color: var(--td-text-color-secondary);
}

.seg-header__edit-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
    background: var(--td-brand-color-1);
  }
}

.basis-matrix__add-seg-col,
.basis-matrix__add-seg-spacer {
  width: 128px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 4px 8px;
}

.add-seg-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 28px;
  padding: 0 10px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
}

.basis-matrix__cell {
  width: 216px;
  flex-shrink: 0;
  height: 100%;
  padding: 6px 10px;
  border: 0;
  border-right: 1px solid var(--td-component-stroke);
  background: transparent;
  text-align: left;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 3px;
  min-width: 0;
  transition: background-color var(--app-motion-fast) ease;

  &:hover {
    background: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
  }

  &.is-selected {
    background: var(--td-brand-color-1);
    box-shadow: inset 0 0 0 1px var(--td-brand-color);
  }
}

.cell-top {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.method-pill {
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  line-height: 1.4;
  white-space: nowrap;
}

.question-indicator {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  color: var(--td-warning-color);
}

.cell-preview {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.cell-empty {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.basis-matrix__std-col {
  padding: 8px 10px;
  border-right: 1px solid var(--td-component-stroke);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  display: flex;
  align-items: center;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &--def {
    width: 240px;
    flex-shrink: 0;
  }
  &--rule {
    width: 240px;
    flex-shrink: 0;
  }
  &--codes {
    width: 180px;
    flex-shrink: 0;
  }
}
</style>
