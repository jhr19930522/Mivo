<template>
  <section
    class="setting-drawer__section regulation-meta-section"
    data-testid="regulation-metadata-panel"
  >
    <div class="section-title-actions">
      <h4 class="setting-drawer__section-title">
        <span>{{ t('knowledgeBase.regulation.metadataTitle') }}</span>
      </h4>
      <button
        v-if="canEdit && !editing"
        type="button"
        class="regulation-meta-edit-btn"
        data-reg-action="start-edit"
        :title="t('common.edit')"
        :aria-label="t('common.edit')"
        @click="startEdit"
      >
        <t-icon name="edit" size="14px" />
        <span>{{ t('common.edit') }}</span>
      </button>
    </div>

    <!-- Read-only / Display mode -->
    <div v-if="!editing" class="regulation-meta-display">
      <template v-if="hasAnyValue">
        <div class="regulation-meta-rows">
          <div class="regulation-meta-row">
            <span class="regulation-meta-label">{{ t('knowledgeBase.regulation.docNumberLabel') }}</span>
            <div class="regulation-meta-value-wrap">
              <span class="regulation-meta-value" data-reg-display="doc_number">
                {{ normalizedMetadata.doc_number || '—' }}
              </span>
              <span
                v-if="fieldProvenance('doc_number')"
                class="regulation-provenance-badge"
                :class="`is-${fieldProvenance('doc_number')}`"
                :data-field-provenance="`doc_number:${fieldProvenance('doc_number')}`"
              >
                {{ provenanceLabel(fieldProvenance('doc_number')!) }}
              </span>
            </div>
          </div>

          <div class="regulation-meta-row">
            <span class="regulation-meta-label">{{ t('knowledgeBase.regulation.issuingAuthorityLabel') }}</span>
            <div class="regulation-meta-value-wrap">
              <span class="regulation-meta-value" data-reg-display="issuing_authority">
                {{ normalizedMetadata.issuing_authority || '—' }}
              </span>
              <span
                v-if="fieldProvenance('issuing_authority')"
                class="regulation-provenance-badge"
                :class="`is-${fieldProvenance('issuing_authority')}`"
                :data-field-provenance="`issuing_authority:${fieldProvenance('issuing_authority')}`"
              >
                {{ provenanceLabel(fieldProvenance('issuing_authority')!) }}
              </span>
            </div>
          </div>

          <div class="regulation-meta-row">
            <span class="regulation-meta-label">{{ t('knowledgeBase.regulation.effectiveDateLabel') }}</span>
            <div class="regulation-meta-value-wrap">
              <span class="regulation-meta-value" data-reg-display="effective_date">
                {{ normalizedEffectiveDate || '—' }}
              </span>
              <span
                v-if="fieldProvenance('effective_date')"
                class="regulation-provenance-badge"
                :class="`is-${fieldProvenance('effective_date')}`"
                :data-field-provenance="`effective_date:${fieldProvenance('effective_date')}`"
              >
                {{ provenanceLabel(fieldProvenance('effective_date')!) }}
              </span>
            </div>
          </div>

          <div class="regulation-meta-row">
            <span class="regulation-meta-label">{{ t('knowledgeBase.regulation.effectivenessStatusLabel') }}</span>
            <div class="regulation-meta-value-wrap">
              <EffectivenessBadge
                v-if="normalizedMetadata.effectiveness_status"
                :status="normalizedMetadata.effectiveness_status"
              />
              <span v-else class="regulation-meta-value" data-reg-display="effectiveness_status">—</span>
              <span
                v-if="effectivenessSourceKey"
                class="regulation-provenance-badge is-source"
                :data-effectiveness-source="normalizedMetadata.effectiveness_source"
              >
                {{ t(effectivenessSourceKey) }}
              </span>
              <span
                v-if="fieldProvenance('effectiveness_status') && fieldProvenance('effectiveness_status') !== normalizedMetadata.effectiveness_source"
                class="regulation-provenance-badge"
                :class="`is-${fieldProvenance('effectiveness_status')}`"
                :data-field-provenance="`effectiveness_status:${fieldProvenance('effectiveness_status')}`"
              >
                {{ provenanceLabel(fieldProvenance('effectiveness_status')!) }}
              </span>
            </div>
          </div>

          <div class="regulation-meta-row">
            <span class="regulation-meta-label">{{ t('knowledgeBase.regulation.businessLinesLabel') }}</span>
            <div class="regulation-meta-value-wrap">
              <div v-if="normalizedBusinessLines.length" class="regulation-line-chips" data-reg-display="business_lines">
                <span
                  v-for="line in normalizedBusinessLines"
                  :key="line"
                  class="regulation-line-chip"
                >
                  {{ line }}
                </span>
              </div>
              <span v-else class="regulation-meta-value" data-reg-display="business_lines">—</span>
              <span
                v-if="fieldProvenance('business_lines')"
                class="regulation-provenance-badge"
                :class="`is-${fieldProvenance('business_lines')}`"
                :data-field-provenance="`business_lines:${fieldProvenance('business_lines')}`"
              >
                {{ provenanceLabel(fieldProvenance('business_lines')!) }}
              </span>
            </div>
          </div>
        </div>
      </template>

      <button
        v-else-if="canEdit"
        type="button"
        class="regulation-meta-empty-action"
        data-reg-action="start-edit-empty"
        @click="startEdit"
      >
        <t-icon name="add" size="14px" />
        <span>{{ t('knowledgeBase.regulation.addMetadataAction') }}</span>
      </button>
      <p v-else class="regulation-meta-empty">
        {{ t('knowledgeBase.regulation.noMetadataYet') }}
      </p>
    </div>

    <!-- Inline Editor (gated by canEdit) -->
    <div v-else class="regulation-meta-editor" data-testid="regulation-metadata-editor">
      <label class="regulation-editor-field">
        <span class="regulation-editor-label">{{ t('knowledgeBase.regulation.docNumberLabel') }}</span>
        <input
          :value="draft.doc_number"
          type="text"
          class="regulation-editor-input"
          :placeholder="t('knowledgeBase.regulation.docNumberPlaceholder')"
          :disabled="saving"
          data-reg-field="doc_number"
          @input="onDocNumberInput"
        />
      </label>

      <label class="regulation-editor-field">
        <span class="regulation-editor-label">{{ t('knowledgeBase.regulation.issuingAuthorityLabel') }}</span>
        <input
          :value="draft.issuing_authority"
          type="text"
          class="regulation-editor-input"
          :placeholder="t('knowledgeBase.regulation.issuingAuthorityPlaceholder')"
          :disabled="saving"
          data-reg-field="issuing_authority"
          @input="onIssuingAuthorityInput"
        />
      </label>

      <div class="regulation-editor-field">
        <span class="regulation-editor-label">{{ t('knowledgeBase.regulation.effectiveDateLabel') }}</span>
        <div class="regulation-editor-date-row">
          <input
            :value="draft.effective_date"
            type="date"
            class="regulation-editor-input regulation-editor-input--date"
            :disabled="saving"
            :aria-label="t('knowledgeBase.regulation.effectiveDateLabel')"
            data-reg-field="effective_date"
            @change="onEffectiveDateChange"
          />
          <button
            v-if="draft.effective_date"
            type="button"
            class="regulation-editor-clear-btn"
            :disabled="saving"
            data-reg-action="clear-effective-date"
            :title="t('knowledgeBase.regulation.clearDate')"
            @click="clearEffectiveDate"
          >
            {{ t('knowledgeBase.regulation.clearDate') }}
          </button>
        </div>
      </div>

      <label class="regulation-editor-field">
        <span class="regulation-editor-label">{{ t('knowledgeBase.regulation.effectivenessStatusLabel') }}</span>
        <select
          :value="draft.effectiveness_status"
          class="regulation-editor-select"
          :disabled="saving"
          data-reg-field="effectiveness_status"
          @change="onEffectivenessStatusChange"
        >
          <option value="" disabled>{{ t('knowledgeBase.regulation.selectEffectivenessStatus') }}</option>
          <option
            v-for="opt in effectivenessOptions"
            :key="opt.value"
            :value="opt.value"
          >
            {{ opt.label }}
          </option>
        </select>
      </label>

      <div class="regulation-editor-field">
        <span class="regulation-editor-label">{{ t('knowledgeBase.regulation.businessLinesLabel') }}</span>
        <div v-if="draft.business_lines.length" class="regulation-line-chips regulation-line-chips--editable">
          <span
            v-for="line in draft.business_lines"
            :key="line"
            class="regulation-line-chip regulation-line-chip--editable"
          >
            <span>{{ line }}</span>
            <button
              type="button"
              class="regulation-line-chip__remove"
              :disabled="saving"
              :data-reg-remove-line="line"
              :aria-label="`${t('common.delete')} ${line}`"
              @click="onRemoveBusinessLine(line)"
            >
              ×
            </button>
          </span>
        </div>
        <div class="regulation-editor-chip-input-row">
          <input
            :value="businessLineInput"
            type="text"
            class="regulation-editor-input"
            :placeholder="t('knowledgeBase.regulation.businessLinesPlaceholder')"
            :disabled="saving"
            data-reg-field="business_line_input"
            @input="onBusinessLineInput"
            @keydown.enter.prevent="onAddBusinessLine"
          />
          <button
            type="button"
            class="regulation-editor-add-chip-btn"
            :disabled="saving || !businessLineInput.trim()"
            data-reg-action="add-business-line"
            @click="onAddBusinessLine"
          >
            {{ t('knowledgeBase.regulation.addBusinessLine') }}
          </button>
        </div>
      </div>

      <div class="regulation-editor-actions">
        <button
          type="button"
          class="regulation-editor-btn"
          :disabled="saving"
          data-reg-action="cancel"
          @click="cancelEdit"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          type="button"
          class="regulation-editor-btn regulation-editor-btn--primary"
          :disabled="saving || !hasPendingChanges"
          data-reg-action="save"
          @click="saveEdit"
        >
          {{ saving ? t('knowledgeBase.regulation.saving') : t('common.save') }}
        </button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { updateKnowledgeRegulationMetadata } from '@/api/regulation'
import EffectivenessBadge from '@/views/knowledge/components/EffectivenessBadge.vue'
import {
  EFFECTIVENESS_STATUS_ORDER,
  addBusinessLinesFromInput,
  applyRegulationMetadataUpdate,
  buildRegulationMetadataPatch,
  createRegulationMetadataDraft,
  hasRegulationMetadata,
  hasRegulationMetadataChanges,
  normalizeBusinessLines,
  normalizeEffectiveDate,
  removeBusinessLine,
  resolveEffectivenessSourceLabelKey,
  resolveFieldProvenance,
  type RegulationFieldKey,
  type RegulationMetadataDraft,
  type RegulationMetadataSnapshot,
} from './regulationMetadataState'

const props = withDefaults(
  defineProps<{
    knowledgeId: string
    metadata: RegulationMetadataSnapshot
    canEdit?: boolean
  }>(),
  {
    canEdit: false,
  },
)

const emit = defineEmits<{
  updated: [snapshot: RegulationMetadataSnapshot]
}>()

const { t } = useI18n()

const editing = ref(false)
const saving = ref(false)
const businessLineInput = ref('')

const normalizedMetadata = computed<RegulationMetadataSnapshot>(() => props.metadata || {})
const normalizedEffectiveDate = computed(() =>
  normalizeEffectiveDate(normalizedMetadata.value.effective_date),
)
const normalizedBusinessLines = computed(() =>
  normalizeBusinessLines(normalizedMetadata.value.business_lines),
)
const hasAnyValue = computed(() => hasRegulationMetadata(normalizedMetadata.value))

const effectivenessSourceKey = computed(() =>
  resolveEffectivenessSourceLabelKey(normalizedMetadata.value.effectiveness_source),
)

const effectivenessOptions = computed(() => [
  { value: EFFECTIVENESS_STATUS_ORDER[0], label: t('knowledgeBase.regulation.statusEffective') },
  {
    value: EFFECTIVENESS_STATUS_ORDER[1],
    label: t('knowledgeBase.regulation.statusPartiallyAmended'),
  },
  { value: EFFECTIVENESS_STATUS_ORDER[2], label: t('knowledgeBase.regulation.statusRepealed') },
  {
    value: EFFECTIVENESS_STATUS_ORDER[3],
    label: t('knowledgeBase.regulation.statusNotYetEffective'),
  },
])

const initialDraft = ref<RegulationMetadataDraft>(
  createRegulationMetadataDraft(props.metadata),
)
const draft = reactive<RegulationMetadataDraft>(
  createRegulationMetadataDraft(props.metadata),
)

function syncDraftFromProps() {
  const next = createRegulationMetadataDraft(props.metadata)
  initialDraft.value = { ...next, business_lines: [...next.business_lines] }
  draft.doc_number = next.doc_number
  draft.issuing_authority = next.issuing_authority
  draft.effective_date = next.effective_date
  draft.effectiveness_status = next.effectiveness_status
  draft.business_lines = [...next.business_lines]
  businessLineInput.value = ''
}

watch(
  () => props.knowledgeId,
  () => {
    editing.value = false
    syncDraftFromProps()
  },
  { immediate: true },
)

watch(
  () => props.metadata,
  () => {
    if (!editing.value) {
      syncDraftFromProps()
    }
  },
  { deep: true },
)

watch(
  () => props.canEdit,
  (editable) => {
    if (!editable && editing.value) {
      editing.value = false
      syncDraftFromProps()
    }
  },
)

const hasPendingChanges = computed(() => {
  const previewDraft: RegulationMetadataDraft = businessLineInput.value.trim()
    ? {
        ...draft,
        business_lines: addBusinessLinesFromInput(draft.business_lines, businessLineInput.value),
      }
    : draft
  return hasRegulationMetadataChanges(initialDraft.value, previewDraft)
})

function fieldProvenance(field: RegulationFieldKey): 'ai' | 'manual' | null {
  return resolveFieldProvenance(normalizedMetadata.value.regulation_meta_source, field)
}

function provenanceLabel(source: 'ai' | 'manual'): string {
  return source === 'ai'
    ? t('knowledgeBase.regulation.provenanceAi')
    : t('knowledgeBase.regulation.provenanceManual')
}

function startEdit() {
  if (!props.canEdit) return
  syncDraftFromProps()
  editing.value = true
}

function cancelEdit() {
  editing.value = false
  syncDraftFromProps()
}

function clearEffectiveDate() {
  draft.effective_date = ''
}

function onDocNumberInput(event: Event) {
  draft.doc_number = (event.target as HTMLInputElement).value
}

function onIssuingAuthorityInput(event: Event) {
  draft.issuing_authority = (event.target as HTMLInputElement).value
}

function onEffectiveDateChange(event: Event) {
  draft.effective_date = (event.target as HTMLInputElement).value
}

function onEffectivenessStatusChange(event: Event) {
  const val = (event.target as HTMLSelectElement).value
  draft.effectiveness_status = val as RegulationMetadataDraft['effectiveness_status']
}

function onBusinessLineInput(event: Event) {
  businessLineInput.value = (event.target as HTMLInputElement).value
}

function onAddBusinessLine() {
  const raw = businessLineInput.value.trim()
  if (!raw) return
  draft.business_lines = addBusinessLinesFromInput(draft.business_lines, raw)
  businessLineInput.value = ''
}

function onRemoveBusinessLine(line: string) {
  draft.business_lines = removeBusinessLine(draft.business_lines, line)
}

async function saveEdit() {
  if (!props.canEdit || saving.value || !props.knowledgeId) return
  if (businessLineInput.value.trim()) {
    onAddBusinessLine()
  }
  const patch = buildRegulationMetadataPatch(initialDraft.value, draft)
  if (Object.keys(patch).length === 0) {
    editing.value = false
    return
  }

  saving.value = true
  try {
    const res = await updateKnowledgeRegulationMetadata(props.knowledgeId, patch)
    const responseData =
      res && typeof res === 'object' && 'data' in res
        ? ((res as { data?: Record<string, unknown> }).data ?? null)
        : null
    const updated = applyRegulationMetadataUpdate(normalizedMetadata.value, patch, responseData)
    emit('updated', updated)
    editing.value = false
    initialDraft.value = createRegulationMetadataDraft(updated)
    draft.doc_number = initialDraft.value.doc_number
    draft.issuing_authority = initialDraft.value.issuing_authority
    draft.effective_date = initialDraft.value.effective_date
    draft.effectiveness_status = initialDraft.value.effectiveness_status
    draft.business_lines = [...initialDraft.value.business_lines]
    MessagePlugin?.success?.(t('common.saveSuccess'))
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('common.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="less">
.regulation-meta-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.section-title-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.regulation-meta-edit-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
    background: var(--td-bg-color-container-hover);
  }
}

.regulation-meta-rows {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.regulation-meta-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  font-size: var(--app-text-sm);
  line-height: 20px;
}

.regulation-meta-label {
  flex: 0 0 92px;
  color: var(--td-text-color-secondary);
  white-space: nowrap;
}

.regulation-meta-value-wrap {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.regulation-meta-value {
  color: var(--td-text-color-primary);
  word-break: break-word;
}

.regulation-provenance-badge {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  height: 18px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-2xs);
  font-weight: 500;
  white-space: nowrap;

  &.is-ai {
    background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
    color: var(--td-brand-color);
  }

  &.is-manual {
    background: var(--td-bg-color-secondarycontainer);
    border: 1px solid var(--td-component-border);
    color: var(--td-text-color-secondary);
  }

  &.is-source {
    background: var(--td-bg-color-secondarycontainer);
    color: var(--td-text-color-secondary);
  }
}

.regulation-line-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.regulation-line-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  border: 1px solid var(--td-component-stroke);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  line-height: 18px;
}

.regulation-line-chip__remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  line-height: 1;
  cursor: pointer;

  &:hover {
    color: var(--td-error-color);
    background: var(--td-error-color-1);
  }
}

.regulation-meta-empty-action {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
}

.regulation-meta-empty {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.regulation-meta-editor {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
}

.regulation-editor-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.regulation-editor-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);
}

.regulation-editor-input,
.regulation-editor-select {
  width: 100%;
  min-width: 0;
  height: 30px;
  padding: 0 8px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-family: var(--app-font-family);
  font-size: var(--app-text-sm);
  box-sizing: border-box;

  &:focus {
    outline: none;
    border-color: var(--td-brand-color);
  }
}

.regulation-editor-date-row,
.regulation-editor-chip-input-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.regulation-editor-clear-btn,
.regulation-editor-add-chip-btn,
.regulation-editor-btn {
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  white-space: nowrap;
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover:not(:disabled) {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }

  &:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
}

.regulation-editor-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 4px;
}

.regulation-editor-btn--primary {
  background: var(--td-brand-color);
  border-color: var(--td-brand-color);
  color: var(--td-text-color-anti);

  &:hover:not(:disabled) {
    background: var(--td-brand-color-active);
    border-color: var(--td-brand-color-active);
    color: var(--td-text-color-anti);
  }
}
</style>
