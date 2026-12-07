<template>
  <div class="rt-tab">
    <!-- KPI Summary Grid -->
    <section class="rt-kpi-grid" aria-label="Training KPIs">
      <div class="rt-kpi-card">
        <span class="rt-kpi-card__label">{{ t('regulationTraining.overview.kpiActiveSamples') }}</span>
        <strong class="rt-kpi-card__value">{{ stats.active_samples }}</strong>
        <span class="rt-kpi-card__sub">
          {{ t('regulationTraining.overview.kpiSamplesSub', { total: stats.total_samples, rejected: stats.rejected_samples }) }}
        </span>
      </div>
      <div class="rt-kpi-card">
        <span class="rt-kpi-card__label">{{ t('regulationTraining.overview.kpiOriginSplit') }}</span>
        <strong class="rt-kpi-card__value">{{ stats.synthetic_samples }} / {{ stats.correction_samples }}</strong>
        <span class="rt-kpi-card__sub">{{ t('regulationTraining.overview.kpiOriginSub') }}</span>
      </div>
      <div class="rt-kpi-card">
        <span class="rt-kpi-card__label">{{ t('regulationTraining.overview.kpiGoldenCount') }}</span>
        <strong class="rt-kpi-card__value">{{ stats.golden_count }}</strong>
        <span class="rt-kpi-card__sub">
          {{ t('regulationTraining.overview.kpiTrapSub', { traps: stats.trap_count }) }}
        </span>
      </div>
      <div class="rt-kpi-card">
        <span class="rt-kpi-card__label">{{ t('regulationTraining.overview.kpiActiveReranker') }}</span>
        <strong class="rt-kpi-card__value rt-kpi-card__value--mono" :title="config?.reranker_active_version || ''">
          {{ config?.reranker_active_version || t('regulationTraining.overview.baseRerankerFallback') }}
        </strong>
        <span class="rt-kpi-card__sub">
          <template v-if="config?.reranker_candidate_version">
            {{ t('regulationTraining.overview.candidateLoaded', { version: config.reranker_candidate_version }) }}
          </template>
          <template v-else>
            {{ t('regulationTraining.overview.noCandidateLoaded') }}
          </template>
        </span>
      </div>
    </section>

    <!-- Teacher Model Card -->
    <section class="rt-card">
      <div class="rt-card__header">
        <div>
          <h3>{{ t('regulationTraining.overview.teacherModelTitle') }}</h3>
          <p class="rt-card__desc">{{ t('regulationTraining.overview.teacherModelDesc') }}</p>
        </div>
        <t-tag size="small" variant="light" :theme="teacherModelId ? 'success' : 'warning'">
          {{ teacherModelId ? t('regulationTraining.overview.configured') : t('regulationTraining.overview.notConfigured') }}
        </t-tag>
      </div>
      <div class="rt-teacher-row">
        <t-select
          v-model="teacherModelId"
          class="rt-teacher-select"
          filterable
          creatable
          clearable
          :placeholder="t('regulationTraining.overview.teacherModelPlaceholder')"
        >
          <t-option
            v-for="opt in teacherModelOptions"
            :key="opt.value"
            :value="opt.value"
            :label="opt.label"
          />
        </t-select>
        <t-button theme="primary" size="small" :loading="savingTeacher" @click="saveTeacherModel">
          {{ t('common.save') }}
        </t-button>
      </div>
    </section>

    <!-- Synthetic Data Generation Card -->
    <section class="rt-card">
      <div class="rt-card__header">
        <div>
          <h3>{{ t('regulationTraining.overview.synthesisTitle') }}</h3>
          <p class="rt-card__desc">{{ t('regulationTraining.overview.synthesisDesc') }}</p>
        </div>
        <t-button theme="primary" size="small" :loading="synthesizing" @click="handleSynthesize">
          <template #icon><t-icon name="play-circle" /></template>
          {{ t('regulationTraining.overview.triggerSynthesis') }}
        </t-button>
      </div>
      <div class="rt-form-grid">
        <div class="rt-field">
          <label>{{ t('regulationTraining.overview.scopeSpaceIdLabel') }}</label>
          <t-input
            v-model="synthesisForm.knowledgeBaseId"
            size="small"
            clearable
            :placeholder="t('regulationTraining.overview.scopeSpaceIdPlaceholder')"
          />
        </div>
        <div class="rt-field">
          <label>{{ t('regulationTraining.overview.scopeDocumentIdLabel') }}</label>
          <t-input
            v-model="synthesisForm.knowledgeId"
            size="small"
            clearable
            :placeholder="t('regulationTraining.overview.scopeDocumentIdPlaceholder')"
          />
        </div>
        <div class="rt-field">
          <label>{{ t('regulationTraining.overview.maxClausesLabel') }}</label>
          <t-input
            v-model="synthesisForm.maxClauses"
            size="small"
            type="number"
            :placeholder="t('regulationTraining.overview.maxClausesPlaceholder')"
          />
        </div>
      </div>
    </section>

    <!-- Training Bundle Export Card -->
    <section class="rt-card">
      <div class="rt-card__header">
        <div>
          <h3>{{ t('regulationTraining.overview.exportTitle') }}</h3>
          <p class="rt-card__desc">{{ t('regulationTraining.overview.exportDesc') }}</p>
        </div>
        <t-button theme="primary" size="small" :loading="creatingExport" @click="handleCreateExport">
          <template #icon><t-icon name="download" /></template>
          {{ t('regulationTraining.overview.exportBundleBtn') }}
        </t-button>
      </div>

      <div class="rt-notice" role="note">
        <t-icon name="info-circle" size="15px" class="rt-notice__icon" />
        <span>{{ t('regulationTraining.overview.goldenNeverExportedNotice') }}</span>
      </div>

      <div v-if="loadingExports" class="rt-state">
        <t-loading size="small" />
        <span>{{ t('common.loading') }}</span>
      </div>
      <div v-else-if="exportsList.length === 0" class="rt-state">
        <span>{{ t('regulationTraining.overview.exportEmpty') }}</span>
      </div>
      <div v-else class="rt-table-wrap">
        <table class="rt-table">
          <thead>
            <tr>
              <th>{{ t('regulationTraining.overview.colExportId') }}</th>
              <th>{{ t('regulationTraining.overview.colSampleCount') }}</th>
              <th>{{ t('regulationTraining.overview.colCreatedAt') }}</th>
              <th class="rt-table__actions-col">{{ t('regulationTraining.common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="exp in exportsList" :key="exp.id">
              <td><code class="rt-code">{{ exp.id }}</code></td>
              <td>{{ exp.sample_count }}</td>
              <td>{{ formatDateTimeCompact(exp.created_at) }}</td>
              <td>
                <div class="rt-table__actions">
                  <t-button
                    size="small"
                    variant="outline"
                    :loading="downloadingId === exp.id"
                    @click="handleDownloadExport(exp)"
                  >
                    <template #icon><t-icon name="download" /></template>
                    {{ t('regulationTraining.overview.downloadZip') }}
                  </t-button>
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
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import type { ModelConfig } from '@/api/model'
import {
  createTrainingExport,
  downloadTrainingExport,
  listTrainingExports,
  triggerTrainingSynthesis,
  updateTrainingConfig,
  type TrainingConfig,
  type TrainingExport,
} from '@/api/training'
import { formatDateTimeCompact, validateSynthesisForm } from './trainingConsoleState'

const props = defineProps<{
  config: TrainingConfig | null
  availableModels: ModelConfig[]
}>()

const emit = defineEmits<{
  'config-updated': [config: TrainingConfig]
  'exports-updated': [exports: TrainingExport[]]
  'refresh-config': []
}>()

const { t } = useI18n()

const teacherModelId = ref('')
const savingTeacher = ref(false)
const synthesizing = ref(false)
const loadingExports = ref(false)
const creatingExport = ref(false)
const downloadingId = ref<string | null>(null)
const exportsList = ref<TrainingExport[]>([])

const synthesisForm = reactive({
  knowledgeBaseId: '',
  knowledgeId: '',
  maxClauses: '100',
})

const stats = computed(() => props.config?.stats ?? {
  total_samples: 0,
  active_samples: 0,
  rejected_samples: 0,
  synthetic_samples: 0,
  correction_samples: 0,
  golden_count: 0,
  trap_count: 0,
})

const teacherModelOptions = computed(() => {
  const seen = new Set<string>()
  const options: Array<{ value: string; label: string }> = []
  for (const model of props.availableModels) {
    const id = String(model.id || '').trim()
    if (!id || seen.has(id)) continue
    seen.add(id)
    const display = model.display_name || model.name || id
    options.push({ value: id, label: `${display} (${id})` })
  }
  const current = teacherModelId.value.trim()
  if (current && !seen.has(current)) {
    options.unshift({ value: current, label: current })
  }
  return options
})

watch(
  () => props.config?.teacher_model_id,
  (next) => {
    teacherModelId.value = next || ''
  },
  { immediate: true },
)

async function loadExports() {
  loadingExports.value = true
  try {
    const res = await listTrainingExports()
    exportsList.value = Array.isArray(res?.data) ? res.data : []
    emit('exports-updated', exportsList.value)
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loadingExports.value = false
  }
}

async function saveTeacherModel() {
  savingTeacher.value = true
  try {
    const res = await updateTrainingConfig({ teacher_model_id: teacherModelId.value.trim() })
    if (res?.data) emit('config-updated', res.data)
    MessagePlugin.success(t('regulationTraining.overview.teacherSaved'))
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    savingTeacher.value = false
  }
}

async function handleSynthesize() {
  const checked = validateSynthesisForm(synthesisForm)
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }
  synthesizing.value = true
  try {
    const res = await triggerTrainingSynthesis(checked.payload)
    const count = res?.data?.queued_clauses ?? 0
    MessagePlugin.success(t('regulationTraining.overview.synthesisQueued', { count }))
    emit('refresh-config')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    synthesizing.value = false
  }
}

async function handleCreateExport() {
  creatingExport.value = true
  try {
    const res = await createTrainingExport()
    const count = res?.data?.sample_count ?? 0
    MessagePlugin.success(t('regulationTraining.overview.exportCreated', { count }))
    await loadExports()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    creatingExport.value = false
  }
}

async function handleDownloadExport(exp: TrainingExport) {
  downloadingId.value = exp.id
  try {
    const blob = await downloadTrainingExport(exp.id)
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `mivo-training-export-${exp.id}.zip`
    link.style.display = 'none'
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    downloadingId.value = null
  }
}

onMounted(() => {
  void loadExports()
})
</script>

<style scoped lang="less">
.rt-tab {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.rt-kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;

  @media (max-width: 860px) {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.rt-kpi-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 14px 16px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  min-width: 0;
}

.rt-kpi-card__label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.rt-kpi-card__value {
  font-size: var(--app-text-2xl);
  font-weight: 600;
  color: var(--td-text-color-primary);
  font-variant-numeric: tabular-nums;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;

  &--mono {
    font-size: var(--app-text-base);
    font-family: var(--td-font-family-code, monospace);
    line-height: 28px;
  }
}

.rt-kpi-card__sub {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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

.rt-teacher-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.rt-teacher-select {
  flex: 1;
  max-width: 480px;
}

.rt-form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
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

.rt-notice {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  border-radius: var(--app-radius-sm);
  background: var(--td-brand-color-light);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
}

.rt-notice__icon {
  flex-shrink: 0;
  color: var(--td-brand-color);
}

.rt-state {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 24px 12px;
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
}

.rt-table__actions-col {
  width: 132px;
  text-align: right;
}

.rt-table__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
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
</style>
