<template>
  <div class="rt-tab">
    <!-- Upload Trained Reranker Weights -->
    <section class="rt-card">
      <div class="rt-card__header">
        <div>
          <h3>{{ t('regulationTraining.models.uploadTitle') }}</h3>
          <p class="rt-card__desc">{{ t('regulationTraining.models.uploadDesc') }}</p>
        </div>
        <t-button theme="primary" size="small" :loading="uploading" @click="handleUpload">
          <template #icon><t-icon name="upload" /></template>
          {{ t('regulationTraining.models.uploadBtn') }}
        </t-button>
      </div>

      <div class="rt-upload-grid">
        <div class="rt-field">
          <label>{{ t('regulationTraining.models.fileLabel') }} *</label>
          <div class="rt-file-picker">
            <input
              ref="fileInputRef"
              type="file"
              accept=".tar.gz,.tgz,application/gzip"
              class="rt-file-input"
              @change="onFileSelected"
            />
            <span v-if="uploadForm.file" class="rt-file-name">{{ selectedFileName }}</span>
            <span v-else class="rt-muted">{{ t('regulationTraining.models.fileHint') }}</span>
          </div>
        </div>
        <div class="rt-field">
          <label>{{ t('regulationTraining.models.versionLabel') }} *</label>
          <t-input
            v-model="uploadForm.version"
            size="small"
            clearable
            :placeholder="t('regulationTraining.models.versionPlaceholder')"
          />
        </div>
        <div class="rt-field">
          <label>{{ t('regulationTraining.models.sha256Label') }} *</label>
          <t-input
            v-model="uploadForm.sha256"
            size="small"
            clearable
            :placeholder="t('regulationTraining.models.sha256Placeholder')"
          />
          <span
            v-if="sha256AutoHashSkipped && !uploadForm.sha256.trim()"
            class="rt-muted"
          >
            {{ t('regulationTraining.models.sha256AutoSkippedHint') }}
          </span>
        </div>
        <div class="rt-field">
          <label>{{ t('regulationTraining.models.exportIdLabel') }}</label>
          <t-select
            v-model="uploadForm.exportId"
            size="small"
            clearable
            filterable
            creatable
            :placeholder="t('regulationTraining.models.exportIdPlaceholder')"
          >
            <t-option
              v-for="exp in exportsList"
              :key="exp.id"
              :value="exp.id"
              :label="`${exp.id} (${exp.sample_count})`"
            />
          </t-select>
        </div>
      </div>
    </section>

    <!-- Gatekeeper Side-by-Side Evaluation Report Card -->
    <section v-if="selectedReport && selectedModel" class="rt-card rt-eval-card">
      <div class="rt-card__header">
        <div>
          <h3>
            {{ t('regulationTraining.models.evalReportTitle', { version: selectedModel.version }) }}
          </h3>
          <p class="rt-card__desc">
            {{ t('regulationTraining.models.evalComparedAgainst', {
              active: selectedReport.active_version || 'base',
              candidate: selectedReport.candidate_version || selectedModel.version,
              time: formatDateTimeCompact(selectedReport.evaluated_at),
            }) }}
          </p>
        </div>
        <div class="rt-eval-badges">
          <t-tag
            size="small"
            variant="light"
            :theme="isTrapZeroRegression(selectedReport) ? 'success' : 'danger'"
          >
            {{ isTrapZeroRegression(selectedReport)
              ? t('regulationTraining.models.trapZeroRegression', { total: selectedReport.trap_total })
              : t('regulationTraining.models.trapRegressionsDetected', {
                regressions: selectedReport.trap_regressions,
                total: selectedReport.trap_total,
              }) }}
          </t-tag>
          <t-tag
            size="small"
            variant="light"
            :theme="selectedReport.gate_passed ? 'success' : 'danger'"
          >
            {{ selectedReport.gate_passed
              ? t('regulationTraining.models.gatePassed')
              : t('regulationTraining.models.gateBlocked') }}
          </t-tag>
        </div>
      </div>

      <div class="rt-eval-grid">
        <div class="rt-metric-box">
          <span class="rt-metric-box__label">MRR@10</span>
          <div class="rt-metric-box__compare">
            <span class="rt-metric-box__side">
              <small>{{ t('regulationTraining.models.metricActive') }}</small>
              <strong>{{ formatEvalMetric(selectedReport.active_mrr10) }}</strong>
            </span>
            <span class="rt-metric-box__arrow" aria-hidden="true">→</span>
            <span class="rt-metric-box__side">
              <small>{{ t('regulationTraining.models.metricCandidate') }}</small>
              <strong>{{ formatEvalMetric(selectedReport.candidate_mrr10) }}</strong>
            </span>
          </div>
          <span class="rt-metric-delta" :class="`is-${mrrDelta.direction}`">
            {{ mrrDelta.formatted }}
          </span>
        </div>

        <div class="rt-metric-box">
          <span class="rt-metric-box__label">Recall@5</span>
          <div class="rt-metric-box__compare">
            <span class="rt-metric-box__side">
              <small>{{ t('regulationTraining.models.metricActive') }}</small>
              <strong>{{ formatEvalMetric(selectedReport.active_recall5) }}</strong>
            </span>
            <span class="rt-metric-box__arrow" aria-hidden="true">→</span>
            <span class="rt-metric-box__side">
              <small>{{ t('regulationTraining.models.metricCandidate') }}</small>
              <strong>{{ formatEvalMetric(selectedReport.candidate_recall5) }}</strong>
            </span>
          </div>
          <span class="rt-metric-delta" :class="`is-${recallDelta.direction}`">
            {{ recallDelta.formatted }}
          </span>
        </div>

        <div class="rt-metric-box">
          <span class="rt-metric-box__label">{{ t('regulationTraining.models.metricGoldenCoverage') }}</span>
          <strong class="rt-metric-box__single">{{ selectedReport.total_items }}</strong>
          <span class="rt-muted">
            {{ t('regulationTraining.models.metricTrapBreakdown', {
              traps: selectedReport.trap_total,
              regressions: selectedReport.trap_regressions,
            }) }}
          </span>
        </div>
      </div>

      <div
        v-if="selectedReport.failure_reasons && selectedReport.failure_reasons.length > 0"
        class="rt-failure-box"
        role="alert"
      >
        <div class="rt-failure-box__title">{{ t('regulationTraining.models.failureReasonsTitle') }}</div>
        <ul class="rt-failure-box__list">
          <li v-for="(reason, idx) in selectedReport.failure_reasons" :key="idx">{{ reason }}</li>
        </ul>
      </div>
    </section>

    <!-- Model Versions Table -->
    <section class="rt-card">
      <div class="rt-card__header">
        <div>
          <h3>{{ t('regulationTraining.models.versionsTitle') }}</h3>
          <p class="rt-card__desc">{{ t('regulationTraining.models.versionsDesc') }}</p>
        </div>
        <t-button size="small" variant="outline" :loading="loading" @click="loadModels">
          <template #icon><t-icon name="refresh" /></template>
          {{ t('common.refresh') }}
        </t-button>
      </div>

      <div v-if="loading && models.length === 0" class="rt-state">
        <t-loading size="small" />
        <span>{{ t('common.loading') }}</span>
      </div>
      <div v-else-if="models.length === 0" class="rt-state">
        <span>{{ t('regulationTraining.models.empty') }}</span>
      </div>
      <div v-else class="rt-table-wrap">
        <table class="rt-table">
          <thead>
            <tr>
              <th>{{ t('regulationTraining.models.colVersion') }}</th>
              <th>{{ t('regulationTraining.models.colState') }}</th>
              <th>{{ t('regulationTraining.models.colSha256') }}</th>
              <th>{{ t('regulationTraining.models.colGate') }}</th>
              <th>{{ t('regulationTraining.models.colCreatedAt') }}</th>
              <th class="rt-table__actions-col">{{ t('regulationTraining.common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="model in models"
              :key="model.id"
              :class="{ 'is-selected': selectedModelId === model.id }"
            >
              <td>
                <code class="rt-code">{{ model.version }}</code>
              </td>
              <td>
                <t-tag size="small" variant="light" :theme="modelStateTheme(model.state)">
                  {{ t(`regulationTraining.models.states.${model.state}`) }}
                </t-tag>
              </td>
              <td>
                <code class="rt-code" :title="model.sha256">{{ shortenSha256(model.sha256) }}</code>
              </td>
              <td>
                <template v-if="model.eval_report">
                  <t-tag
                    size="small"
                    variant="light"
                    :theme="model.eval_report.gate_passed ? 'success' : 'danger'"
                  >
                    {{ model.eval_report.gate_passed
                      ? t('regulationTraining.models.gatePassed')
                      : t('regulationTraining.models.gateBlocked') }}
                  </t-tag>
                </template>
                <span v-else class="rt-muted">{{ t('regulationTraining.models.notEvaluated') }}</span>
              </td>
              <td>{{ formatDateTimeCompact(model.activated_at || model.created_at) }}</td>
              <td>
                <div class="rt-table__actions">
                  <t-button
                    v-if="model.eval_report"
                    size="small"
                    variant="text"
                    @click="selectedModelId = model.id"
                  >
                    {{ t('regulationTraining.models.viewReportBtn') }}
                  </t-button>
                  <t-button
                    v-if="canEvaluateModel(model)"
                    size="small"
                    variant="outline"
                    :loading="busyActionId === `eval:${model.id}`"
                    @click="handleEvaluate(model)"
                  >
                    {{ t('regulationTraining.models.evaluateBtn') }}
                  </t-button>
                  <t-popconfirm
                    v-if="model.state !== 'active' && model.state !== 'retired'"
                    :content="t('regulationTraining.models.activateConfirm', { version: model.version })"
                    :confirm-btn="{ content: t('regulationTraining.models.activateBtn'), theme: 'primary' }"
                    :cancel-btn="{ content: t('common.cancel') }"
                    placement="bottom-right"
                    @confirm="handleActivate(model)"
                  >
                    <t-button
                      size="small"
                      theme="primary"
                      :disabled="!canActivateModel(model)"
                      :loading="busyActionId === `activate:${model.id}`"
                    >
                      {{ t('regulationTraining.models.activateBtn') }}
                    </t-button>
                  </t-popconfirm>
                  <t-popconfirm
                    v-if="canRollbackModel(model)"
                    :content="t('regulationTraining.models.rollbackConfirm', { version: model.version })"
                    :confirm-btn="{ content: t('regulationTraining.models.rollbackBtn'), theme: 'warning' }"
                    :cancel-btn="{ content: t('common.cancel') }"
                    placement="bottom-right"
                    @confirm="handleRollback(model)"
                  >
                    <t-button
                      size="small"
                      variant="outline"
                      theme="warning"
                      :loading="busyActionId === `rollback:${model.id}`"
                    >
                      {{ t('regulationTraining.models.rollbackBtn') }}
                    </t-button>
                  </t-popconfirm>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  activateModelVersion,
  evaluateModelVersion,
  listModelVersions,
  rollbackModelVersion,
  uploadModelVersion,
  type ModelVersion,
  type TrainingExport,
} from '@/api/training'
import {
  MAX_CLIENT_SHA256_BYTES,
  canActivateModel,
  canEvaluateModel,
  canRollbackModel,
  computeEvalDelta,
  formatDateTimeCompact,
  formatEvalMetric,
  isTrapZeroRegression,
  modelStateTheme,
  shortenSha256,
  shouldAutoHashModelArchive,
  validateModelUploadForm,
} from './trainingConsoleState'

defineProps<{
  exportsList: TrainingExport[]
}>()

const emit = defineEmits<{
  'models-changed': []
}>()

const { t } = useI18n()

const fileInputRef = ref<HTMLInputElement | null>(null)
const selectedFileName = ref('')
const sha256AutoHashSkipped = ref(false)
const uploading = ref(false)
const loading = ref(false)
const busyActionId = ref<string | null>(null)
const models = ref<ModelVersion[]>([])
const selectedModelId = ref<string | null>(null)

const uploadForm = reactive<{
  file: File | null
  version: string
  sha256: string
  exportId: string
}>({
  file: null,
  version: '',
  sha256: '',
  exportId: '',
})

const selectedModel = computed(
  () => models.value.find((item) => item.id === selectedModelId.value) ?? null,
)
const selectedReport = computed(() => selectedModel.value?.eval_report ?? null)
const mrrDelta = computed(() =>
  selectedReport.value
    ? computeEvalDelta(selectedReport.value.active_mrr10, selectedReport.value.candidate_mrr10)
    : { delta: 0, formatted: '—', direction: 'flat' as const },
)
const recallDelta = computed(() =>
  selectedReport.value
    ? computeEvalDelta(selectedReport.value.active_recall5, selectedReport.value.candidate_recall5)
    : { delta: 0, formatted: '—', direction: 'flat' as const },
)

async function computeFileSha256Hex(file: File): Promise<string> {
  if (file.size > MAX_CLIENT_SHA256_BYTES) return ''
  if (typeof crypto === 'undefined' || !crypto.subtle) return ''
  try {
    const buffer = await file.arrayBuffer()
    const digest = await crypto.subtle.digest('SHA-256', buffer)
    return Array.from(new Uint8Array(digest))
      .map((byte) => byte.toString(16).padStart(2, '0'))
      .join('')
  } catch {
    return ''
  }
}

async function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0] ?? null
  uploadForm.file = file
  selectedFileName.value = file?.name || ''
  sha256AutoHashSkipped.value = Boolean(file) && !shouldAutoHashModelArchive(file)
  if (file && !sha256AutoHashSkipped.value && !uploadForm.sha256.trim()) {
    const hex = await computeFileSha256Hex(file)
    if (hex && uploadForm.file === file && !uploadForm.sha256.trim()) {
      uploadForm.sha256 = hex
    }
  }
}

async function loadModels() {
  loading.value = true
  try {
    const res = await listModelVersions()
    models.value = Array.isArray(res?.data) ? res.data : []
    if (!selectedModelId.value) {
      const withReport = models.value.find((m) => m.eval_report)
      if (withReport) selectedModelId.value = withReport.id
    }
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loading.value = false
  }
}

async function handleUpload() {
  const checked = validateModelUploadForm(uploadForm)
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }
  uploading.value = true
  try {
    const res = await uploadModelVersion(checked.payload)
    MessagePlugin.success(t('regulationTraining.models.uploadSuccess'))
    uploadForm.file = null
    uploadForm.version = ''
    uploadForm.sha256 = ''
    uploadForm.exportId = ''
    selectedFileName.value = ''
    sha256AutoHashSkipped.value = false
    if (fileInputRef.value) fileInputRef.value.value = ''
    await loadModels()
    if (res?.data?.id) selectedModelId.value = res.data.id
    emit('models-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    uploading.value = false
  }
}

async function handleEvaluate(model: ModelVersion) {
  busyActionId.value = `eval:${model.id}`
  try {
    const res = await evaluateModelVersion(model.id)
    const updated = res?.data
    await loadModels()
    selectedModelId.value = updated?.id || model.id
    if (updated?.eval_report?.gate_passed) {
      MessagePlugin.success(t('regulationTraining.models.evaluatePassed'))
    } else {
      MessagePlugin.warning(t('regulationTraining.models.evaluateBlocked'))
    }
    emit('models-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    busyActionId.value = null
  }
}

async function handleActivate(model: ModelVersion) {
  if (!canActivateModel(model)) return
  busyActionId.value = `activate:${model.id}`
  try {
    await activateModelVersion(model.id)
    MessagePlugin.success(t('regulationTraining.models.activateSuccess', { version: model.version }))
    await loadModels()
    emit('models-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    busyActionId.value = null
  }
}

async function handleRollback(model: ModelVersion) {
  if (!canRollbackModel(model)) return
  busyActionId.value = `rollback:${model.id}`
  try {
    await rollbackModelVersion(model.id)
    MessagePlugin.success(t('regulationTraining.models.rollbackSuccess', { version: model.version }))
    await loadModels()
    emit('models-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    busyActionId.value = null
  }
}

onMounted(() => {
  void loadModels()
})
</script>

<style scoped lang="less">
.rt-tab {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.rt-card {
  padding: 16px 18px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.rt-card__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;

  h3 {
    margin: 0 0 4px;
    font-size: var(--app-text-lg);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.rt-card__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.rt-upload-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;

  @media (max-width: 780px) {
    grid-template-columns: 1fr;
  }
}

.rt-field {
  display: flex;
  flex-direction: column;
  gap: 6px;

  label {
    font-size: var(--app-text-sm);
    font-weight: 500;
    color: var(--td-text-color-primary);
  }
}

.rt-file-picker {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.rt-file-input {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-primary);
}

.rt-file-name {
  font-size: var(--app-text-xs);
  color: var(--td-brand-color);
  word-break: break-all;
}

.rt-eval-card {
  border-color: var(--td-brand-color);
}

.rt-eval-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.rt-eval-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;

  @media (max-width: 780px) {
    grid-template-columns: 1fr;
  }
}

.rt-metric-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
}

.rt-metric-box__label {
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.rt-metric-box__compare {
  display: flex;
  align-items: center;
  gap: 10px;
}

.rt-metric-box__side {
  display: flex;
  flex-direction: column;
  gap: 2px;

  small {
    font-size: var(--app-text-2xs);
    color: var(--td-text-color-placeholder);
  }

  strong {
    font-size: var(--app-text-lg);
    font-variant-numeric: tabular-nums;
    color: var(--td-text-color-primary);
  }
}

.rt-metric-box__arrow {
  color: var(--td-text-color-placeholder);
}

.rt-metric-box__single {
  font-size: var(--app-text-2xl);
  font-variant-numeric: tabular-nums;
  color: var(--td-text-color-primary);
}

.rt-metric-delta {
  font-size: var(--app-text-xs);
  font-weight: 600;
  font-variant-numeric: tabular-nums;

  &.is-up {
    color: var(--td-success-color);
  }

  &.is-down {
    color: var(--td-error-color);
  }

  &.is-flat {
    color: var(--td-text-color-secondary);
  }
}

.rt-failure-box {
  padding: 10px 12px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-error-color-3);
  background: var(--td-error-color-1);
}

.rt-failure-box__title {
  margin-bottom: 4px;
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-error-color);
}

.rt-failure-box__list {
  margin: 0;
  padding-left: 18px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.rt-state {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 28px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.rt-table-wrap {
  overflow-x: auto;
}

.rt-table {
  width: 100%;
  border-collapse: collapse;

  th,
  td {
    padding: 9px 10px;
    text-align: left;
    border-bottom: 1px solid var(--td-component-stroke);
    font-size: var(--app-text-sm);
  }

  th {
    color: var(--td-text-color-secondary);
    font-weight: 500;
    font-size: var(--app-text-xs);
  }

  tr.is-selected {
    background: var(--app-selection-bg);
  }
}

.rt-table__actions-col {
  min-width: 220px;
  text-align: right;
}

.rt-table__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 6px;
}

.rt-code {
  padding: 1px 5px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  font-family: var(--td-font-family-code, monospace);
  font-size: var(--app-text-xs);
}

.rt-muted {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}
</style>
