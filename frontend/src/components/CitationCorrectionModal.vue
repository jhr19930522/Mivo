<template>
  <t-dialog
    :visible="visible"
    :header="t('chat.citationCorrection.dialogTitle')"
    width="560px"
    :close-on-overlay-click="false"
    :destroy-on-close="true"
    @update:visible="onVisibleChange"
    @close="close"
  >
    <div class="cc-modal">
      <p class="cc-modal__desc">{{ t('chat.citationCorrection.dialogDesc') }}</p>

      <div v-if="forbiddenError" class="cc-alert cc-alert--warning" role="alert">
        <t-icon name="lock-on" size="16px" class="cc-alert__icon" />
        <div class="cc-alert__body">
          <div class="cc-alert__title">{{ t('chat.citationCorrection.errors.forbiddenTitle') }}</div>
          <div class="cc-alert__text">{{ t('chat.citationCorrection.errors.forbiddenEditorRequired') }}</div>
        </div>
      </div>

      <section class="cc-wrong-card">
        <div class="cc-wrong-card__header">
          <span class="cc-wrong-card__badge">{{ t('chat.citationCorrection.misRetrievedBadge') }}</span>
          <span class="cc-wrong-card__title" :title="wrongTitleDisplay">{{ wrongTitleDisplay }}</span>
        </div>
        <div class="cc-wrong-card__meta">
          <span class="cc-wrong-card__meta-item">
            <span class="cc-wrong-card__meta-label">{{ t('chat.citationCorrection.wrongDocumentIdLabel') }}</span>
            <code class="cc-code">{{ form.wrongKnowledgeId || '—' }}</code>
          </span>
          <span class="cc-wrong-card__meta-item">
            <span class="cc-wrong-card__meta-label">
              {{ chunkFallback ? t('chat.citationCorrection.wrongChunkFallbackLabel') : t('chat.citationCorrection.wrongClauseLabel') }}
            </span>
            <code class="cc-code">{{ wrongClauseDisplay || '—' }}</code>
          </span>
        </div>
      </section>

      <div class="cc-field">
        <label class="cc-field__label">{{ t('chat.citationCorrection.queryLabel') }} *</label>
        <t-textarea
          v-model="form.query"
          :autosize="{ minRows: 2, maxRows: 4 }"
          :placeholder="t('chat.citationCorrection.queryPlaceholder')"
        />
      </div>

      <section class="cc-correct-box">
        <div class="cc-correct-box__header">
          <div>
            <h4 class="cc-correct-box__title">{{ t('chat.citationCorrection.bindCorrectTitle') }}</h4>
            <p class="cc-correct-box__hint">{{ t('chat.citationCorrection.bindCorrectHint') }}</p>
          </div>
          <t-button
            v-if="form.wrongKnowledgeId"
            size="small"
            variant="outline"
            @click="useCurrentDocument"
          >
            {{ t('chat.citationCorrection.useSameDocument') }}
          </t-button>
        </div>

        <div class="cc-correct-grid">
          <div class="cc-field">
            <label class="cc-field__label">{{ t('chat.citationCorrection.correctDocumentLabel') }}</label>
            <t-input
              v-model="form.correctKnowledgeId"
              clearable
              :placeholder="t('chat.citationCorrection.correctDocumentPlaceholder')"
              @change="clearClausePreview"
            />
          </div>
          <div class="cc-field">
            <label class="cc-field__label">{{ t('chat.citationCorrection.correctClauseLabel') }}</label>
            <div class="cc-clause-input-row">
              <t-input
                v-model="form.correctClauseKey"
                clearable
                :placeholder="t('chat.citationCorrection.correctClausePlaceholder')"
                @change="clearClausePreview"
              />
              <t-button
                size="small"
                variant="outline"
                :loading="previewLoading"
                :disabled="!canPreviewClause"
                @click="previewCorrectClause"
              >
                {{ t('chat.citationCorrection.previewClause') }}
              </t-button>
            </div>
          </div>
        </div>

        <div v-if="clausePreview" class="cc-clause-preview">
          <div v-if="clausePreview.title" class="cc-clause-preview__title">{{ clausePreview.title }}</div>
          <p v-if="clausePreview.excerpt" class="cc-clause-preview__excerpt">{{ clausePreview.excerpt }}</p>
        </div>
        <div v-else-if="clausePreviewError" class="cc-clause-preview-error">
          {{ clausePreviewError }}
        </div>
      </section>

      <div class="cc-trap-row">
        <t-checkbox v-model="form.isTrapCandidate">
          {{ t('chat.citationCorrection.trapCandidateLabel') }}
        </t-checkbox>
        <p class="cc-trap-row__hint">{{ t('chat.citationCorrection.trapCandidateHint') }}</p>
      </div>
    </div>

    <template #footer>
      <div class="cc-modal__footer">
        <t-button variant="outline" @click="close">{{ t('common.cancel') }}</t-button>
        <t-button theme="primary" :loading="submitting" @click="handleSubmit">
          {{ t('chat.citationCorrection.submit') }}
        </t-button>
      </div>
    </template>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getRegulationClause } from '@/api/regulation'
import { createCitationCorrection, type CreateCitationCorrectionResult } from '@/api/training'
import {
  buildInitialCorrectionForm,
  extractClausePreviewExcerpt,
  isChunkFallbackClause,
  isForbiddenCorrectionError,
  resolveWrongClauseDisplay,
  validateCitationCorrectionForm,
  type CitationCorrectionTarget,
  type ClausePreviewSnippet,
} from './citationCorrectionState'

const props = defineProps<{
  visible: boolean
  target: CitationCorrectionTarget | null
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  submitted: [result: CreateCitationCorrectionResult]
}>()

const { t } = useI18n()

const form = reactive(buildInitialCorrectionForm(props.target))
const submitting = ref(false)
const forbiddenError = ref(false)
const previewLoading = ref(false)
const clausePreview = ref<ClausePreviewSnippet | null>(null)
const clausePreviewError = ref('')

const wrongTitleDisplay = computed(
  () => props.target?.wrongDocumentTitle || form.wrongKnowledgeId || t('chat.citationCorrection.unknownDocument'),
)
const wrongClauseDisplay = computed(() => resolveWrongClauseDisplay(props.target) || form.wrongClauseKey)
const chunkFallback = computed(() => isChunkFallbackClause(props.target))
const canPreviewClause = computed(
  () => Boolean(form.correctKnowledgeId.trim() && form.correctClauseKey.trim()),
)

function resetFromTarget() {
  const initial = buildInitialCorrectionForm(props.target)
  form.query = initial.query
  form.wrongKnowledgeId = initial.wrongKnowledgeId
  form.wrongClauseKey = initial.wrongClauseKey
  form.correctKnowledgeId = initial.correctKnowledgeId
  form.correctClauseKey = initial.correctClauseKey
  form.isTrapCandidate = initial.isTrapCandidate
  forbiddenError.value = false
  clausePreview.value = null
  clausePreviewError.value = ''
}

watch(
  () => [props.visible, props.target] as const,
  ([isVisible]) => {
    if (isVisible) resetFromTarget()
  },
  { immediate: true },
)

function onVisibleChange(next: boolean) {
  emit('update:visible', next)
}

function close() {
  emit('update:visible', false)
}

function clearClausePreview() {
  clausePreview.value = null
  clausePreviewError.value = ''
}

function useCurrentDocument() {
  form.correctKnowledgeId = form.wrongKnowledgeId
  clearClausePreview()
}

async function previewCorrectClause() {
  const knowledgeId = form.correctKnowledgeId.trim()
  const clauseKey = form.correctClauseKey.trim()
  if (!knowledgeId || !clauseKey) return
  previewLoading.value = true
  clausePreview.value = null
  clausePreviewError.value = ''
  try {
    const res = await getRegulationClause(knowledgeId, clauseKey)
    const snippet = extractClausePreviewExcerpt(res?.data)
    if (!snippet) {
      clausePreviewError.value = t('chat.citationCorrection.clausePreviewNotFound')
      return
    }
    clausePreview.value = snippet
  } catch (error: any) {
    clausePreviewError.value = error?.message || t('chat.citationCorrection.clausePreviewFailed')
  } finally {
    previewLoading.value = false
  }
}

async function handleSubmit() {
  forbiddenError.value = false
  const checked = validateCitationCorrectionForm(form, {
    sessionId: props.target?.sessionId,
    messageId: props.target?.messageId,
  })
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }

  submitting.value = true
  try {
    const res = await createCitationCorrection(checked.payload)
    const data = res?.data
    MessagePlugin.success(
      data?.training_sample_id
        ? t('chat.citationCorrection.submitSuccessWithSample')
        : t('chat.citationCorrection.submitSuccess'),
    )
    if (data) emit('submitted', data)
    emit('update:visible', false)
  } catch (error: any) {
    if (isForbiddenCorrectionError(error)) {
      forbiddenError.value = true
      return
    }
    MessagePlugin.error(error?.message || t('chat.citationCorrection.submitFailed'))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped lang="less">
.cc-modal {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.cc-modal__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
}

.cc-alert {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--td-warning-color-3);
  background: var(--td-warning-color-1);
  color: var(--td-text-color-primary);
}

.cc-alert__icon {
  flex-shrink: 0;
  margin-top: 2px;
  color: var(--td-warning-color);
}

.cc-alert__body {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.cc-alert__title {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.cc-alert__text {
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
}

.cc-wrong-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
}

.cc-wrong-card__header {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.cc-wrong-card__badge {
  flex-shrink: 0;
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--td-error-color-1);
  color: var(--td-error-color);
  font-size: var(--app-text-xs);
  font-weight: 600;
  line-height: 18px;
}

.cc-wrong-card__title {
  min-width: 0;
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.cc-wrong-card__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
}

.cc-wrong-card__meta-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.cc-wrong-card__meta-label {
  flex-shrink: 0;
  color: var(--td-text-color-placeholder);
}

.cc-code {
  padding: 1px 5px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-family: var(--td-font-family-code, monospace);
  font-size: var(--app-text-xs);
  word-break: break-all;
}

.cc-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cc-field__label {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.cc-correct-box {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border-radius: var(--app-radius-md);
  border: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
}

.cc-correct-box__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.cc-correct-box__title {
  margin: 0 0 2px;
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.cc-correct-box__hint {
  margin: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.cc-correct-grid {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cc-clause-input-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.cc-clause-preview {
  padding: 10px 12px;
  border-radius: var(--app-radius-sm);
  border-left: 2px solid var(--td-brand-color);
  background: var(--td-bg-color-secondarycontainer);
}

.cc-clause-preview__title {
  margin-bottom: 4px;
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-brand-color);
}

.cc-clause-preview__excerpt {
  margin: 0;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
}

.cc-clause-preview-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.cc-trap-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.cc-trap-row__hint {
  margin: 0;
  padding-left: 22px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.cc-modal__footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
</style>
