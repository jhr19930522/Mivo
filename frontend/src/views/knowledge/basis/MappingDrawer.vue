<template>
  <t-drawer
    :visible="visible"
    size="560px"
    placement="right"
    :header="drawerTitle"
    :footer="false"
    :close-on-overlay-click="!saving"
    @close="closeDrawer"
  >
    <div v-if="item" class="mapping-drawer" data-testid="mapping-drawer">
      <!-- Item Identity Summary -->
      <div class="drawer-meta-bar">
        <span v-if="item.code" class="meta-code">{{ item.code }}</span>
        <span v-if="item.name_en" class="meta-en">{{ item.name_en }}</span>
        <span v-if="item.data_format" class="meta-pill">{{ item.data_format }}</span>
        <span v-if="segment" class="meta-pill meta-pill--segment">{{ segment.name }}</span>
        <span v-if="item.pending_verification" class="meta-pill meta-pill--warn">
          {{ $t('basis.matrix.pendingVerificationBadge') }}
        </span>
      </div>

      <!-- Standard Basis Section -->
      <section class="drawer-section" data-testid="mapping-drawer-standard">
        <header class="drawer-section__head">
          <h4 class="drawer-section__title">{{ $t('basis.drawer.standardSectionTitle') }}</h4>
          <button
            v-if="standardReadable && hasAnchor(item.source_anchor)"
            type="button"
            class="anchor-link-btn"
            data-testid="mapping-source-anchor"
            @click="emit('jump-anchor', item.source_anchor!)"
          >
            <t-icon name="jump" size="13px" />
            <span>{{ formatAnchorLabel(item.source_anchor!) }}</span>
          </button>
        </header>

        <div
          v-if="!standardReadable"
          class="redacted-banner"
          data-testid="mapping-drawer-redacted-notice"
        >
          <t-icon name="lock-on" size="14px" />
          <span>{{ $t('basis.drawer.standardRedactedNotice') }}</span>
        </div>

        <div v-else class="kv-grid">
          <div class="kv-row">
            <span class="kv-label">{{ $t('basis.drawer.definitionLabel') }}</span>
            <span class="kv-value">{{ item.definition || '-' }}</span>
          </div>
          <div class="kv-row">
            <span class="kv-label">{{ $t('basis.drawer.fillingRuleLabel') }}</span>
            <span class="kv-value">{{ item.filling_rule || '-' }}</span>
          </div>
          <div class="kv-row">
            <span class="kv-label">{{ $t('basis.drawer.codeValuesLabel') }}</span>
            <span class="kv-value kv-value--pre">{{ item.code_values || '-' }}</span>
          </div>
          <div v-if="item.is_formula || item.formula" class="kv-row">
            <span class="kv-label">{{ $t('basis.drawer.formulaLabel') }}</span>
            <code class="kv-code">{{ item.formula || '-' }}</code>
          </div>
        </div>
      </section>

      <!-- Cross-system Correspondences -->
      <section
        v-if="standardReadable && itemCorrespondences.length > 0"
        class="drawer-section"
        data-testid="mapping-drawer-correspondences"
      >
        <header class="drawer-section__head">
          <h4 class="drawer-section__title">{{ $t('basis.drawer.correspondencesTitle') }}</h4>
        </header>
        <ul class="corr-list">
          <li v-for="corr in itemCorrespondences" :key="corr.id" class="corr-item">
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
            <span class="corr-note">{{ corr.diff_note || corr.source_note || corr.to_item_id }}</span>
          </li>
        </ul>
      </section>

      <!-- Bank Basis Mapping Facets (when a Segment is selected) -->
      <template v-if="segment">
        <div v-if="!editable" class="readonly-hint">
          <t-icon name="info-circle" size="13px" />
          <span>{{ $t('basis.drawer.readOnlyHint') }}</span>
        </div>

        <!-- Business Facet -->
        <section class="drawer-section" data-testid="mapping-drawer-business">
          <header class="drawer-section__head">
            <h4 class="drawer-section__title">{{ $t('basis.drawer.businessFacetTitle') }}</h4>
          </header>

          <div v-if="!editable" class="kv-grid">
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.sourceSystemLabel') }}</span>
              <span class="kv-value">{{ form.source_system || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.screenLabel') }}</span>
              <span class="kv-value">{{ form.screen || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.screenFieldLabel') }}</span>
              <span class="kv-value">{{ form.screen_field || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.businessRuleLabel') }}</span>
              <span class="kv-value kv-value--pre">{{ form.business_rule || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.remarksLabel') }}</span>
              <span class="kv-value kv-value--pre">{{ form.remarks || '-' }}</span>
            </div>
          </div>

          <div v-else class="form-grid">
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.sourceSystemLabel') }}</span>
              <t-input v-model="form.source_system" size="small" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.screenLabel') }}</span>
              <t-input v-model="form.screen" size="small" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.screenFieldLabel') }}</span>
              <t-input v-model="form.screen_field" size="small" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.businessRuleLabel') }}</span>
              <t-textarea v-model="form.business_rule" :autosize="{ minRows: 2, maxRows: 6 }" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.remarksLabel') }}</span>
              <t-textarea v-model="form.remarks" :autosize="{ minRows: 2, maxRows: 4 }" />
            </label>
          </div>
        </section>

        <!-- Technical Facet -->
        <section class="drawer-section" data-testid="mapping-drawer-technical">
          <header class="drawer-section__head">
            <h4 class="drawer-section__title">{{ $t('basis.drawer.technicalFacetTitle') }}</h4>
          </header>

          <div v-if="!editable" class="kv-grid">
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.mappingMethodLabel') }}</span>
              <span class="kv-value">{{ $t(resolveMappingMethodLabelKey(form.mapping_method)) }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.expressionLabel') }}</span>
              <code class="kv-code">{{ form.expression || '-' }}</code>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.sourceFieldsLabel') }}</span>
              <div class="source-field-chips">
                <span
                  v-for="(sf, idx) in form.source_fields"
                  :key="idx"
                  class="sf-chip"
                >
                  {{ [sf.table, sf.field].filter(Boolean).join('.') }}
                  <template v-if="sf.label"> ({{ sf.label }})</template>
                </span>
                <span v-if="!form.source_fields.length">-</span>
              </div>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.measureLabel') }}</span>
              <span class="kv-value">{{ form.measure || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.dimensionFilterLabel') }}</span>
              <span class="kv-value kv-value--pre">{{ form.dimension_filter || '-' }}</span>
            </div>
          </div>

          <div v-else class="form-grid">
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.mappingMethodLabel') }}</span>
              <t-select v-model="form.mapping_method" size="small" clearable>
                <t-option
                  v-for="method in MAPPING_METHODS"
                  :key="method"
                  :value="method"
                  :label="$t(resolveMappingMethodLabelKey(method))"
                />
              </t-select>
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.expressionLabel') }}</span>
              <t-textarea v-model="form.expression" :autosize="{ minRows: 2, maxRows: 5 }" />
            </label>

            <div class="form-field">
              <div class="form-label-row">
                <span class="form-label">{{ $t('basis.drawer.sourceFieldsLabel') }}</span>
                <button type="button" class="mini-link-btn" @click="addSourceField">
                  + {{ $t('basis.drawer.addSourceField') }}
                </button>
              </div>
              <div v-if="form.source_fields.length" class="sf-editor-list">
                <div v-for="(sf, idx) in form.source_fields" :key="idx" class="sf-editor-row">
                  <t-input
                    v-model="sf.table"
                    size="small"
                    :placeholder="$t('basis.drawer.sourceFieldTablePlaceholder')"
                  />
                  <t-input
                    v-model="sf.field"
                    size="small"
                    :placeholder="$t('basis.drawer.sourceFieldNamePlaceholder')"
                  />
                  <t-input
                    v-model="sf.label"
                    size="small"
                    :placeholder="$t('basis.drawer.sourceFieldLabelPlaceholder')"
                  />
                  <button
                    type="button"
                    class="icon-del-btn"
                    :title="$t('basis.drawer.removeSourceField')"
                    @click="removeSourceField(idx)"
                  >
                    <t-icon name="close" size="13px" />
                  </button>
                </div>
              </div>
            </div>

            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.measureLabel') }}</span>
              <t-input v-model="form.measure" size="small" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.dimensionFilterLabel') }}</span>
              <t-textarea v-model="form.dimension_filter" :autosize="{ minRows: 2, maxRows: 4 }" />
            </label>
          </div>
        </section>

        <!-- Satisfaction & Open Questions -->
        <section class="drawer-section" data-testid="mapping-drawer-satisfaction">
          <header class="drawer-section__head">
            <h4 class="drawer-section__title">{{ $t('basis.drawer.satisfactionSectionTitle') }}</h4>
          </header>

          <div v-if="!editable" class="kv-grid">
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.satisfactionLabel') }}</span>
              <span class="kv-value">
                {{ $t(resolveSatisfactionTone(form.satisfaction).labelKey) }}
              </span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.satisfactionNoteLabel') }}</span>
              <span class="kv-value kv-value--pre">{{ form.satisfaction_note || '-' }}</span>
            </div>
            <div class="kv-row">
              <span class="kv-label">{{ $t('basis.drawer.openQuestionLabel') }}</span>
              <span class="kv-value kv-value--pre">{{ form.open_question || '-' }}</span>
            </div>
          </div>

          <div v-else class="form-grid">
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.satisfactionLabel') }}</span>
              <t-select v-model="form.satisfaction" size="small" clearable>
                <t-option
                  v-for="sat in BASIS_SATISFACTIONS"
                  :key="sat"
                  :value="sat"
                  :label="$t(resolveSatisfactionTone(sat).labelKey)"
                />
              </t-select>
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.satisfactionNoteLabel') }}</span>
              <t-textarea v-model="form.satisfaction_note" :autosize="{ minRows: 2, maxRows: 4 }" />
            </label>
            <label class="form-field">
              <span class="form-label">{{ $t('basis.drawer.openQuestionLabel') }}</span>
              <t-textarea v-model="form.open_question" :autosize="{ minRows: 2, maxRows: 4 }" />
            </label>
          </div>
        </section>

        <footer v-if="editable" class="drawer-footer">
          <t-button variant="outline" size="small" :disabled="saving" @click="closeDrawer">
            {{ $t('basis.common.cancel') }}
          </t-button>
          <t-button
            theme="primary"
            size="small"
            :loading="saving"
            data-testid="mapping-drawer-save"
            @click="handleSave"
          >
            {{ $t('basis.common.save') }}
          </t-button>
        </footer>
      </template>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  BasisSatisfaction,
  BasisSegment,
  BasisSourceAnchor,
  ItemMapping,
  MappingMethod,
  ReportingItem,
  ReportingItemCorrespondence,
  SourceFieldRef,
  UpsertItemMappingPayload,
} from '../../../api/basis'
import {
  BASIS_SATISFACTIONS,
  MAPPING_METHODS,
  resolveMappingMethodLabelKey,
  resolveSatisfactionTone,
} from './basisState'

const props = withDefaults(
  defineProps<{
    visible: boolean
    item: ReportingItem | null
    segment: BasisSegment | null
    mapping: ItemMapping | null
    correspondences?: ReportingItemCorrespondence[]
    standardReadable?: boolean
    editable?: boolean
    saving?: boolean
  }>(),
  {
    visible: false,
    item: null,
    segment: null,
    mapping: null,
    correspondences: () => [],
    standardReadable: true,
    editable: false,
    saving: false,
  },
)

const emit = defineEmits<{
  'update:visible': [visible: boolean]
  save: [payload: { mapping: UpsertItemMappingPayload; mapId?: string }]
  'jump-anchor': [anchor: BasisSourceAnchor]
}>()

const { t } = useI18n()

const form = reactive<{
  source_system: string
  screen: string
  screen_field: string
  business_rule: string
  remarks: string
  mapping_method: MappingMethod | ''
  expression: string
  source_fields: SourceFieldRef[]
  measure: string
  dimension_filter: string
  satisfaction: BasisSatisfaction | ''
  satisfaction_note: string
  open_question: string
}>({
  source_system: '',
  screen: '',
  screen_field: '',
  business_rule: '',
  remarks: '',
  mapping_method: '',
  expression: '',
  source_fields: [],
  measure: '',
  dimension_filter: '',
  satisfaction: '',
  satisfaction_note: '',
  open_question: '',
})

const resetFormFromMapping = (mapping: ItemMapping | null) => {
  form.source_system = mapping?.source_system ?? ''
  form.screen = mapping?.screen ?? ''
  form.screen_field = mapping?.screen_field ?? ''
  form.business_rule = mapping?.business_rule ?? ''
  form.remarks = mapping?.remarks ?? ''
  form.mapping_method = mapping?.mapping_method ?? ''
  form.expression = mapping?.expression ?? ''
  form.source_fields = Array.isArray(mapping?.source_fields)
    ? mapping.source_fields.map((sf) => ({
        table: sf.table ?? '',
        field: sf.field ?? '',
        label: sf.label ?? '',
      }))
    : []
  form.measure = mapping?.measure ?? ''
  form.dimension_filter = mapping?.dimension_filter ?? ''
  form.satisfaction = mapping?.satisfaction ?? ''
  form.satisfaction_note = mapping?.satisfaction_note ?? ''
  form.open_question = mapping?.open_question ?? ''
}

watch(
  () => [props.visible, props.item?.id, props.segment?.id, props.mapping?.id, props.mapping?.updated_at],
  () => {
    if (props.visible) {
      resetFormFromMapping(props.mapping)
    }
  },
  { immediate: true },
)

const drawerTitle = computed(() => {
  if (!props.item) return t('basis.drawer.title')
  return props.item.name
})

const itemCorrespondences = computed(() => {
  if (!props.item) return []
  return (props.correspondences ?? []).filter(
    (c) => c.from_item_id === props.item?.id || c.to_item_id === props.item?.id,
  )
})

const hasAnchor = (anchor?: BasisSourceAnchor | null): boolean =>
  Boolean(anchor && (anchor.knowledge_id || anchor.clause_id || anchor.clause_key))

const formatAnchorLabel = (anchor: BasisSourceAnchor): string => {
  if (anchor.clause_key) {
    return t('basis.drawer.anchorClause', { clause: anchor.clause_key })
  }
  if (anchor.sheet && anchor.row) {
    return t('basis.drawer.anchorSheetRow', { sheet: anchor.sheet, row: anchor.row })
  }
  return t('basis.drawer.anchorOpenSource')
}

const addSourceField = () => {
  form.source_fields.push({ table: '', field: '', label: '' })
}

const removeSourceField = (idx: number) => {
  form.source_fields.splice(idx, 1)
}

const closeDrawer = () => {
  if (props.saving) return
  emit('update:visible', false)
}

const handleSave = () => {
  if (!props.item || !props.segment || props.saving) return
  const cleanedFields = form.source_fields
    .map((sf) => ({
      table: sf.table?.trim() || '',
      field: sf.field?.trim() || '',
      label: sf.label?.trim() || '',
    }))
    .filter((sf) => sf.table || sf.field || sf.label)

  const payload: UpsertItemMappingPayload = {
    id: props.mapping?.id,
    segment_id: props.segment.id,
    reporting_item_id: props.item.id,
    source_system: form.source_system.trim(),
    screen: form.screen.trim(),
    screen_field: form.screen_field.trim(),
    business_rule: form.business_rule.trim(),
    remarks: form.remarks.trim(),
    mapping_method: form.mapping_method || null,
    expression: form.expression.trim(),
    source_fields: cleanedFields,
    measure: form.measure.trim(),
    dimension_filter: form.dimension_filter.trim(),
    satisfaction: form.satisfaction || null,
    satisfaction_note: form.satisfaction_note.trim(),
    open_question: form.open_question.trim(),
  }

  emit('save', { mapping: payload, mapId: props.mapping?.id })
}
</script>

<style scoped lang="less">
.mapping-drawer {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-bottom: 16px;
}

.drawer-meta-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.meta-code {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
}

.meta-en {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.meta-pill {
  font-size: var(--app-text-xs);
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);

  &--segment {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
    font-weight: 500;
  }

  &--warn {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
}

.drawer-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
}

.drawer-section__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.drawer-section__title {
  margin: 0;
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.anchor-link-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border: 1px solid var(--td-brand-color-3);
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-1);
  color: var(--td-brand-color-7);
  font-size: var(--app-text-xs);
  cursor: pointer;

  &:hover {
    background: var(--td-brand-color-2);
  }
}

.redacted-banner,
.readonly-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-xs);
}

.redacted-banner {
  background: var(--td-warning-color-1);
  color: var(--td-warning-color-7);
  border: 1px solid var(--td-warning-color-3);
}

.readonly-hint {
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}

.kv-grid {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.kv-row {
  display: grid;
  grid-template-columns: 92px 1fr;
  gap: 8px;
  font-size: var(--app-text-xs);
  line-height: 1.5;
}

.kv-label {
  color: var(--td-text-color-secondary);
  font-weight: 500;
}

.kv-value {
  color: var(--td-text-color-primary);
  word-break: break-word;

  &--pre {
    white-space: pre-wrap;
  }
}

.kv-code {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 4px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  white-space: pre-wrap;
  word-break: break-word;
}

.corr-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.corr-item {
  display: flex;
  align-items: center;
  gap: 8px;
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

.source-field-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.sf-chip {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.form-label-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.form-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);
}

.mini-link-btn {
  border: 0;
  background: transparent;
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  cursor: pointer;
  padding: 0;

  &:hover {
    text-decoration: underline;
  }
}

.sf-editor-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sf-editor-row {
  display: grid;
  grid-template-columns: 1fr 1fr 1fr 24px;
  gap: 6px;
  align-items: center;
}

.icon-del-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &:hover {
    border-color: var(--td-error-color);
    color: var(--td-error-color);
  }
}

.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
}
</style>
