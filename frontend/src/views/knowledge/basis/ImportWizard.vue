<template>
  <t-drawer
    :visible="visible"
    size="720px"
    placement="right"
    :header="$t('basis.import.title')"
    :footer="false"
    :close-on-overlay-click="!busy"
    @close="handleClose"
  >
    <div class="import-wizard" data-testid="import-wizard">
      <!-- Step Indicator -->
      <ol class="wizard-steps" data-testid="import-wizard-steps">
        <li
          class="wizard-step"
          :class="{ 'is-active': activeStep === 1, 'is-done': activeStep > 1 }"
          data-step="1"
        >
          <span class="wizard-step__num">1</span>
          <span>{{ $t('basis.import.stepSource') }}</span>
        </li>
        <li
          class="wizard-step"
          :class="{ 'is-active': activeStep === 2, 'is-done': activeStep > 2 }"
          data-step="2"
        >
          <span class="wizard-step__num">2</span>
          <span>{{ $t('basis.import.stepAnalyze') }}</span>
        </li>
        <li
          class="wizard-step"
          :class="{ 'is-active': activeStep === 3 }"
          data-step="3"
        >
          <span class="wizard-step__num">3</span>
          <span>{{ $t('basis.import.stepReview') }}</span>
        </li>
      </ol>

      <!-- Step 1: Select source, target, system & version -->
      <section v-if="activeStep === 1" class="wizard-pane" data-testid="import-step-1">
        <div class="source-mode-tabs">
          <button
            type="button"
            class="mode-tab-btn"
            :class="{ 'is-active': sourceMode === 'upload' }"
            data-source-mode="upload"
            @click="sourceMode = 'upload'"
          >
            <t-icon name="upload" size="14px" />
            <span>{{ $t('basis.import.sourceUpload') }}</span>
          </button>
          <button
            type="button"
            class="mode-tab-btn"
            :class="{ 'is-active': sourceMode === 'knowledge' }"
            data-source-mode="knowledge"
            @click="sourceMode = 'knowledge'"
          >
            <t-icon name="file" size="14px" />
            <span>{{ $t('basis.import.sourceKnowledge') }}</span>
          </button>
        </div>

        <div v-if="sourceMode === 'upload'" class="form-field">
          <span class="form-label is-required">{{ $t('basis.import.uploadFileLabel') }}</span>
          <label class="upload-dropzone" data-testid="import-upload-dropzone">
            <input
              type="file"
              accept=".xlsx,.xls"
              class="upload-input"
              data-testid="import-file-input"
              @change="handleFileChange"
            />
            <t-icon name="cloud-upload" size="22px" />
            <span v-if="selectedFile" class="upload-filename">{{ selectedFile.name }}</span>
            <span v-else class="upload-hint">{{ $t('basis.import.uploadFileHint') }}</span>
          </label>
        </div>

        <div v-else class="form-field">
          <span class="form-label is-required">{{ $t('basis.import.selectDocumentLabel') }}</span>
          <t-select
            v-model="selectedKnowledgeId"
            size="small"
            filterable
            :placeholder="$t('basis.import.selectDocumentPlaceholder')"
            data-testid="import-knowledge-select"
          >
            <t-option
              v-for="doc in documents"
              :key="doc.id"
              :value="doc.id"
              :label="doc.title || doc.file_name || doc.id"
            />
          </t-select>
          <span v-if="!documents.length" class="form-hint">
            {{ $t('basis.import.noDocumentsHint') }}
          </span>
        </div>

        <div class="form-row-two">
          <label class="form-field">
            <span class="form-label is-required">{{ $t('basis.import.targetLabel') }}</span>
            <t-select v-model="target" size="small" data-testid="import-target-select">
              <t-option
                v-if="canImportStandard"
                value="standard"
                :label="$t('basis.import.targetStandard')"
              />
              <t-option
                v-if="canImportBank"
                value="bank"
                :label="$t('basis.import.targetBank')"
              />
            </t-select>
          </label>

          <label class="form-field">
            <span class="form-label">{{ $t('basis.import.systemCodeLabel') }}</span>
            <t-select
              v-model="systemCode"
              size="small"
              clearable
              :placeholder="$t('basis.import.systemCodePlaceholder')"
            >
              <t-option
                v-for="code in REPORTING_SYSTEM_CODES"
                :key="code"
                :value="code"
                :label="$t(resolveSystemCodeLabelKey(code))"
              />
            </t-select>
          </label>
        </div>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.import.versionLabel') }}</span>
          <t-input
            v-model="versionLabel"
            size="small"
            :placeholder="$t('basis.import.versionPlaceholder')"
            data-testid="import-version-input"
          />
        </label>

        <div v-if="step1Error" class="inline-alert is-danger">{{ step1Error }}</div>

        <footer class="wizard-footer">
          <t-button variant="outline" size="small" :disabled="submitting" @click="handleClose">
            {{ $t('basis.common.cancel') }}
          </t-button>
          <t-button
            theme="primary"
            size="small"
            :loading="submitting"
            data-testid="import-start-btn"
            @click="handleStartImport"
          >
            {{ $t('basis.import.startAnalyzeAction') }}
          </t-button>
        </footer>
      </section>

      <!-- Step 2: Analyzing / Error -->
      <section v-else-if="activeStep === 2" class="wizard-pane" data-testid="import-step-2">
        <div v-if="currentJob?.status === 'failed'" class="analyze-failed" data-testid="import-failed-box">
          <t-icon name="error-circle" size="24px" />
          <div class="analyze-failed__body">
            <h4>{{ $t('basis.import.analyzeFailedTitle') }}</h4>
            <p class="analyze-failed__msg">
              {{ currentJob.error || $t('basis.import.analyzeFailedDefault') }}
            </p>
          </div>
        </div>

        <div v-else class="analyze-progress" data-testid="import-analyzing-box">
          <t-loading size="medium" />
          <h4>{{ $t('basis.import.analyzingTitle') }}</h4>
          <p class="analyze-progress__desc">{{ $t('basis.import.analyzingDesc') }}</p>
        </div>

        <div v-if="currentJob?.status === 'failed' && showPlanEditor" class="plan-editor-box">
          <span class="form-label">{{ $t('basis.import.planJsonLabel') }}</span>
          <t-textarea
            v-model="planJsonText"
            :autosize="{ minRows: 8, maxRows: 16 }"
            data-testid="import-plan-json-input"
          />
          <span v-if="planJsonError" class="form-error">{{ planJsonError }}</span>
        </div>

        <footer class="wizard-footer">
          <t-button variant="outline" size="small" :disabled="updatingPlan" @click="resetToStep1">
            {{ $t('basis.import.backToSource') }}
          </t-button>
          <template v-if="currentJob?.status === 'failed'">
            <t-button
              variant="outline"
              size="small"
              :disabled="updatingPlan"
              @click="togglePlanEditor"
            >
              {{ showPlanEditor ? $t('basis.import.hidePlanEditor') : $t('basis.import.editPlanToRetry') }}
            </t-button>
            <t-button
              v-if="showPlanEditor"
              theme="primary"
              size="small"
              :loading="updatingPlan"
              data-testid="import-retry-plan-btn"
              @click="handleUpdatePlan(true)"
            >
              {{ $t('basis.import.retryWithPlan') }}
            </t-button>
          </template>
        </footer>
      </section>

      <!-- Step 3: Preview & Confirm Apply -->
      <section v-else class="wizard-pane" data-testid="import-step-3">
        <div v-if="preview?.matched_profile_name" class="inline-alert is-info">
          <t-icon name="check-circle" size="14px" />
          <span>
            {{ $t('basis.import.matchedProfileBanner', { name: preview.matched_profile_name }) }}
          </span>
        </div>

        <!-- Summary KPI Grid -->
        <div class="kpi-grid" data-testid="import-preview-summary">
          <div class="kpi-card">
            <span class="kpi-card__num">{{ preview?.summary?.table_count ?? 0 }}</span>
            <span class="kpi-card__label">{{ $t('basis.import.summaryTables') }}</span>
          </div>
          <div class="kpi-card">
            <span class="kpi-card__num">{{ preview?.summary?.item_count ?? 0 }}</span>
            <span class="kpi-card__label">{{ $t('basis.import.summaryItems') }}</span>
          </div>
          <div class="kpi-card">
            <span class="kpi-card__num">{{ preview?.summary?.segment_count ?? 0 }}</span>
            <span class="kpi-card__label">{{ $t('basis.import.summarySegments') }}</span>
          </div>
          <div class="kpi-card">
            <span class="kpi-card__num">{{ preview?.summary?.mapping_count ?? 0 }}</span>
            <span class="kpi-card__label">{{ $t('basis.import.summaryMappings') }}</span>
          </div>
        </div>

        <!-- Warnings & Unmatched Columns -->
        <div
          v-if="unmatchedColumns.length > 0 || previewWarnings.length > 0"
          class="preview-section is-warning"
          data-testid="import-unmatched-section"
        >
          <h4 class="preview-section__title">
            {{ $t('basis.import.warningsAndUnmatchedTitle', { count: unmatchedColumns.length + previewWarnings.length }) }}
          </h4>
          <ul v-if="unmatchedColumns.length > 0" class="compact-list">
            <li v-for="(col, idx) in unmatchedColumns" :key="`u-${idx}`">
              <code>{{ col.sheet }}!{{ col.col_letter }}</code> — {{ col.header }}
            </li>
          </ul>
          <ul v-if="previewWarnings.length > 0" class="compact-list">
            <li v-for="(warn, idx) in previewWarnings" :key="`w-${idx}`">{{ warn }}</li>
          </ul>
        </div>

        <!-- Detected Tables Preview -->
        <div v-if="previewTables.length > 0" class="preview-section" data-testid="import-tables-section">
          <h4 class="preview-section__title">{{ $t('basis.import.detectedTablesTitle') }}</h4>
          <ul class="compact-list">
            <li v-for="(tbl, idx) in previewTables" :key="`t-${idx}`" class="table-preview-row">
              <span class="table-preview-name">{{ tbl.name }}</span>
              <span v-if="tbl.code" class="mono-pill">{{ tbl.code }}</span>
              <span class="muted-meta">
                {{
                  $t('basis.import.tablePreviewCounts', {
                    items: tbl.items?.length ?? 0,
                    segments: tbl.segments?.length ?? 0,
                  })
                }}
              </span>
            </li>
          </ul>
        </div>

        <!-- De-identification Review (ADR-0009 Line 1) -->
        <div class="preview-section" data-testid="import-deidentify-section">
          <h4 class="preview-section__title">{{ $t('basis.import.deidentifyTitle') }}</h4>

          <div v-if="droppedColumns.length > 0" class="sub-block" data-testid="import-dropped-columns">
            <div class="sub-block__label">
              {{ $t('basis.import.droppedColumnsTitle', { count: droppedColumns.length }) }}
            </div>
            <div class="pill-wrap">
              <span v-for="(dc, idx) in droppedColumns" :key="`dc-${idx}`" class="dropped-pill">
                {{ dc.col_letter }}: {{ dc.header }}
              </span>
            </div>
          </div>

          <div v-if="deidentifyHits.length > 0" class="sub-block" data-testid="import-deidentify-hits">
            <div class="sub-block__label">
              {{ $t('basis.import.deidentifyHitsTitle', { count: deidentifyHits.length }) }}
            </div>
            <ul class="compact-list">
              <li v-for="(hit, idx) in deidentifyHits.slice(0, 30)" :key="`h-${idx}`">
                <code>{{ hit.sheet }}!{{ hit.col }}{{ hit.row }}</code>:
                <strong>{{ hit.matched_term }}</strong> → {{ hit.replacement }}
                <span v-if="hit.count > 1" class="muted-meta">(×{{ hit.count }})</span>
              </li>
            </ul>
          </div>
          <p v-else-if="droppedColumns.length === 0" class="muted-hint">
            {{ $t('basis.import.deidentifyNoHits') }}
          </p>

          <!-- Custom De-identification Terms -->
          <div class="custom-terms-box">
            <span class="form-label">{{ $t('basis.import.customTermsLabel') }}</span>
            <div v-if="customTerms.length > 0" class="pill-wrap" data-testid="import-custom-terms-list">
              <span v-for="term in customTerms" :key="term" class="term-pill">
                <span>{{ term }}</span>
                <button
                  type="button"
                  class="term-pill__del"
                  :aria-label="$t('basis.import.removeCustomTerm')"
                  @click="removeCustomTerm(term)"
                >
                  ×
                </button>
              </span>
            </div>
            <div class="custom-terms-row">
              <t-input
                v-model="customTermDraft"
                size="small"
                :placeholder="$t('basis.import.customTermsPlaceholder')"
                data-testid="custom-terms-input"
              />
              <t-button
                variant="outline"
                size="small"
                :disabled="updatingPlan"
                data-testid="add-custom-terms-btn"
                @click="handleAddCustomTerms"
              >
                {{ $t('basis.import.addTermsAction') }}
              </t-button>
              <t-button
                theme="default"
                variant="outline"
                size="small"
                :loading="updatingPlan"
                data-testid="repreview-btn"
                @click="handleUpdatePlan(false)"
              >
                {{ $t('basis.import.repreviewAction') }}
              </t-button>
            </div>
          </div>
        </div>

        <!-- Standard Basis Wording Diffs (Q28) -->
        <div
          v-if="standardDiffs.length > 0"
          class="preview-section"
          data-testid="import-standard-diffs"
        >
          <h4 class="preview-section__title">
            {{ $t('basis.import.standardDiffsTitle', { count: standardDiffs.length }) }}
          </h4>
          <p class="muted-hint">{{ $t('basis.import.standardDiffsHint') }}</p>
          <ul class="diff-list">
            <li v-for="(diff, idx) in standardDiffs" :key="`d-${idx}`" class="diff-card">
              <div class="diff-card__head">
                <span class="mono-pill">{{ diff.item_code || '-' }}</span>
                <strong>{{ diff.item_name }}</strong>
              </div>
              <div
                v-for="(fd, fIdx) in diff.field_diffs"
                :key="`fd-${fIdx}`"
                class="diff-field-row"
              >
                <span class="diff-field-name">{{ fd.field }}</span>
                <div class="diff-values">
                  <div class="diff-val is-std">
                    <span class="diff-tag">{{ $t('basis.import.diffStandardLabel') }}</span>
                    <span>{{ fd.standard_value || '-' }}</span>
                  </div>
                  <div class="diff-val is-ext">
                    <span class="diff-tag">{{ $t('basis.import.diffExtractedLabel') }}</span>
                    <span>{{ fd.extracted_value || '-' }}</span>
                  </div>
                </div>
              </div>
            </li>
          </ul>
        </div>

        <!-- Optional Plan JSON Editor -->
        <div class="preview-section">
          <div class="section-toggle-row">
            <h4 class="preview-section__title">{{ $t('basis.import.advancedPlanTitle') }}</h4>
            <button
              type="button"
              class="mini-link-btn"
              data-testid="toggle-plan-editor"
              @click="togglePlanEditor"
            >
              {{ showPlanEditor ? $t('basis.import.hidePlanEditor') : $t('basis.import.showPlanEditor') }}
            </button>
          </div>
          <div v-if="showPlanEditor" class="plan-editor-box">
            <t-textarea
              v-model="planJsonText"
              :autosize="{ minRows: 8, maxRows: 16 }"
              data-testid="import-plan-json-input"
            />
            <span v-if="planJsonError" class="form-error">{{ planJsonError }}</span>
            <div class="plan-editor-actions">
              <t-button
                variant="outline"
                size="small"
                :loading="updatingPlan"
                data-testid="apply-plan-json-btn"
                @click="handleUpdatePlan(true)"
              >
                {{ $t('basis.import.rerunWithEditedPlan') }}
              </t-button>
            </div>
          </div>
        </div>

        <!-- Apply Options -->
        <div class="form-row-two">
          <label class="form-field">
            <span class="form-label">{{ $t('basis.import.saveProfileNameLabel') }}</span>
            <t-input
              v-model="saveProfileName"
              size="small"
              :placeholder="$t('basis.import.saveProfileNamePlaceholder')"
            />
          </label>
          <label class="form-field">
            <span class="form-label">{{ $t('basis.import.versionLabel') }}</span>
            <t-input
              v-model="versionLabel"
              size="small"
              :placeholder="$t('basis.import.versionPlaceholder')"
            />
          </label>
        </div>

        <footer class="wizard-footer">
          <t-button variant="outline" size="small" :disabled="applying" @click="resetToStep1">
            {{ $t('basis.import.backToSource') }}
          </t-button>
          <t-button
            theme="primary"
            size="small"
            :loading="applying"
            :disabled="updatingPlan"
            data-testid="apply-import-btn"
            @click="handleApply"
          >
            {{ $t('basis.import.confirmApplyAction') }}
          </t-button>
        </footer>
      </section>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  applyBasisImportJob,
  createBasisImportFromKnowledge,
  createBasisImportUpload,
  getBasisImportJob,
  updateBasisImportPlan,
  type BasisImportApplyResult,
  type BasisImportJob,
  type BasisImportSource,
  type BasisImportTarget,
  type ReportingSystemCode,
} from '@/api/basis'
import {
  REPORTING_SYSTEM_CODES,
  mergeCustomDeidentifyTerms,
  resolveSystemCodeLabelKey,
} from './basisState'

export interface ImportKnowledgeOption {
  id: string
  title?: string
  file_name?: string
  file_type?: string
}

const props = withDefaults(
  defineProps<{
    visible: boolean
    kbId: string
    defaultTarget?: BasisImportTarget
    canImportStandard?: boolean
    canImportBank?: boolean
    documents?: ImportKnowledgeOption[]
    initialJob?: BasisImportJob | null
    pollIntervalMs?: number
  }>(),
  {
    visible: false,
    defaultTarget: 'bank',
    canImportStandard: true,
    canImportBank: true,
    documents: () => [],
    initialJob: null,
    pollIntervalMs: 2000,
  },
)

const emit = defineEmits<{
  'update:visible': [visible: boolean]
  applied: [result: BasisImportApplyResult]
}>()

const { t } = useI18n()

const sourceMode = ref<BasisImportSource>('upload')
const selectedFile = ref<File | null>(null)
const selectedKnowledgeId = ref('')
const target = ref<BasisImportTarget>(props.defaultTarget)
const systemCode = ref<ReportingSystemCode | ''>('')
const versionLabel = ref('')
const step1Error = ref('')

const currentJob = ref<BasisImportJob | null>(null)
const submitting = ref(false)
const updatingPlan = ref(false)
const applying = ref(false)

const customTerms = ref<string[]>([])
const customTermDraft = ref('')
const showPlanEditor = ref(false)
const planJsonText = ref('')
const planJsonError = ref('')
const saveProfileName = ref('')

let pollTimer: ReturnType<typeof setTimeout> | null = null

const stopPolling = () => {
  if (pollTimer !== null) {
    clearTimeout(pollTimer)
    pollTimer = null
  }
}

const syncFromJob = (job: BasisImportJob | null) => {
  currentJob.value = job
  if (!job) return
  if (job.preview?.custom_terms) {
    customTerms.value = [...job.preview.custom_terms]
  }
  if (job.preview?.system_code && !systemCode.value) {
    systemCode.value = job.preview.system_code
  }
  if (job.preview?.version_label && !versionLabel.value) {
    versionLabel.value = job.preview.version_label
  }
  if (job.preview?.matched_profile_name && !saveProfileName.value) {
    saveProfileName.value = job.preview.matched_profile_name
  }
  if (job.plan) {
    planJsonText.value = JSON.stringify(job.plan, null, 2)
  }
}

const schedulePoll = () => {
  stopPolling()
  if (!props.visible || !currentJob.value || currentJob.value.status !== 'analyzing') return
  const jobId = currentJob.value.id
  pollTimer = setTimeout(async () => {
    try {
      const res = await getBasisImportJob(props.kbId, jobId)
      if (res?.data) {
        syncFromJob(res.data)
        if (res.data.status === 'analyzing') {
          schedulePoll()
        }
      }
    } catch {
      schedulePoll()
    }
  }, props.pollIntervalMs)
}

watch(
  () => [props.visible, props.initialJob?.id, props.defaultTarget],
  () => {
    if (!props.visible) {
      stopPolling()
      return
    }
    step1Error.value = ''
    planJsonError.value = ''
    showPlanEditor.value = false
    if (props.initialJob) {
      syncFromJob(props.initialJob)
      if (props.initialJob.status === 'analyzing') {
        schedulePoll()
      }
    } else {
      currentJob.value = null
      selectedFile.value = null
      selectedKnowledgeId.value = ''
      customTerms.value = []
      customTermDraft.value = ''
      saveProfileName.value = ''
      systemCode.value = ''
      versionLabel.value = ''
      target.value =
        props.defaultTarget === 'standard' && props.canImportStandard
          ? 'standard'
          : props.canImportBank
            ? 'bank'
            : 'standard'
    }
  },
  { immediate: true },
)

onBeforeUnmount(stopPolling)

const activeStep = computed<1 | 2 | 3>(() => {
  const job = currentJob.value
  if (!job) return 1
  if (job.status === 'analyzing' || job.status === 'failed') return 2
  return 3
})

const busy = computed(() => submitting.value || updatingPlan.value || applying.value)
const preview = computed(() => currentJob.value?.preview ?? null)
const previewTables = computed(() => preview.value?.tables ?? [])
const unmatchedColumns = computed(() => preview.value?.unmatched_columns ?? [])
const previewWarnings = computed(() => preview.value?.warnings ?? [])
const standardDiffs = computed(() => preview.value?.standard_diffs ?? [])
const droppedColumns = computed(() => preview.value?.dropped_columns ?? [])
const deidentifyHits = computed(
  () => preview.value?.deidentify_hits ?? currentJob.value?.deidentify_hits ?? [],
)

const handleFileChange = (event: Event) => {
  const input = event.target as HTMLInputElement | null
  selectedFile.value = input?.files?.[0] ?? null
  step1Error.value = ''
}

const handleStartImport = async () => {
  if (submitting.value) return
  step1Error.value = ''

  if (sourceMode.value === 'upload' && !selectedFile.value) {
    step1Error.value = t('basis.import.errorFileRequired')
    return
  }
  if (sourceMode.value === 'knowledge' && !selectedKnowledgeId.value) {
    step1Error.value = t('basis.import.errorKnowledgeRequired')
    return
  }

  submitting.value = true
  try {
    let res
    if (sourceMode.value === 'upload' && selectedFile.value) {
      const formData = new FormData()
      formData.append('file', selectedFile.value)
      formData.append('target', target.value)
      if (systemCode.value) formData.append('system_code', systemCode.value)
      if (versionLabel.value.trim()) formData.append('version_label', versionLabel.value.trim())
      res = await createBasisImportUpload(props.kbId, formData)
    } else {
      res = await createBasisImportFromKnowledge(props.kbId, {
        knowledge_id: selectedKnowledgeId.value,
        target: target.value,
        system_code: systemCode.value || undefined,
        version_label: versionLabel.value.trim() || undefined,
      })
    }
    if (res?.data) {
      syncFromJob(res.data)
      if (res.data.status === 'analyzing') {
        schedulePoll()
      }
    }
  } catch (error: any) {
    step1Error.value = error?.message || t('basis.import.startFailed')
  } finally {
    submitting.value = false
  }
}

const handleAddCustomTerms = () => {
  const merged = mergeCustomDeidentifyTerms(customTerms.value, customTermDraft.value)
  customTerms.value = merged
  customTermDraft.value = ''
}

const removeCustomTerm = (term: string) => {
  customTerms.value = customTerms.value.filter((item) => item !== term)
}

const togglePlanEditor = () => {
  showPlanEditor.value = !showPlanEditor.value
  planJsonError.value = ''
  if (showPlanEditor.value && !planJsonText.value && currentJob.value?.plan) {
    planJsonText.value = JSON.stringify(currentJob.value.plan, null, 2)
  }
}

const handleUpdatePlan = async (includeEditedPlan: boolean) => {
  if (!currentJob.value || updatingPlan.value) return
  planJsonError.value = ''

  if (customTermDraft.value.trim()) {
    handleAddCustomTerms()
  }

  let parsedPlan: Record<string, unknown> | undefined
  if (includeEditedPlan) {
    try {
      const parsed = JSON.parse(planJsonText.value)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        planJsonError.value = t('basis.import.errorInvalidPlanJson')
        return
      }
      parsedPlan = parsed as Record<string, unknown>
    } catch {
      planJsonError.value = t('basis.import.errorInvalidPlanJson')
      return
    }
  }

  updatingPlan.value = true
  try {
    const res = await updateBasisImportPlan(props.kbId, currentJob.value.id, {
      plan: parsedPlan,
      custom_terms: [...customTerms.value],
    })
    if (res?.data) {
      syncFromJob(res.data)
      MessagePlugin?.success?.(t('basis.import.repreviewSuccess'))
    }
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.import.repreviewFailed'))
  } finally {
    updatingPlan.value = false
  }
}

const handleApply = async () => {
  if (!currentJob.value || applying.value) return
  applying.value = true
  try {
    const res = await applyBasisImportJob(props.kbId, currentJob.value.id, {
      save_profile_name: saveProfileName.value.trim() || undefined,
      system_code: systemCode.value || undefined,
      version_label: versionLabel.value.trim() || undefined,
    })
    MessagePlugin?.success?.(t('basis.import.applySuccess'))
    if (res?.data) {
      emit('applied', res.data)
    }
    emit('update:visible', false)
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.import.applyFailed'))
  } finally {
    applying.value = false
  }
}

const resetToStep1 = () => {
  stopPolling()
  currentJob.value = null
  step1Error.value = ''
  planJsonError.value = ''
  showPlanEditor.value = false
}

const handleClose = () => {
  if (busy.value) return
  stopPolling()
  emit('update:visible', false)
}
</script>

<style scoped lang="less">
.import-wizard {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.wizard-steps {
  display: flex;
  align-items: center;
  gap: 12px;
  list-style: none;
  margin: 0;
  padding: 0 0 10px;
  border-bottom: 1px solid var(--td-component-stroke);
}

.wizard-step {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);

  &__num {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: var(--td-bg-color-secondarycontainer);
    font-weight: 600;
  }

  &.is-active {
    color: var(--td-brand-color);
    font-weight: 600;

    .wizard-step__num {
      background: var(--td-brand-color);
      color: #fff;
    }
  }

  &.is-done {
    color: var(--td-success-color-7);

    .wizard-step__num {
      background: var(--td-success-color-1);
      color: var(--td-success-color-7);
    }
  }
}

.wizard-pane {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.source-mode-tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}

.mode-tab-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 36px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  font-weight: 500;
  cursor: pointer;

  &.is-active {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
  }
}

.upload-dropzone {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 24px 16px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  cursor: pointer;

  &:hover {
    border-color: var(--td-brand-color);
  }
}

.upload-input {
  position: absolute;
  inset: 0;
  opacity: 0;
  cursor: pointer;
}

.upload-filename {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.upload-hint {
  font-size: var(--app-text-xs);
}

.form-row-two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.form-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);

  &.is-required::after {
    content: ' *';
    color: var(--td-error-color);
  }
}

.form-hint,
.muted-hint,
.muted-meta {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  margin: 0;
}

.form-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.inline-alert {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-xs);

  &.is-danger {
    background: var(--td-error-color-1);
    color: var(--td-error-color-7);
    border: 1px solid var(--td-error-color-3);
  }
  &.is-info {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
    border: 1px solid var(--td-brand-color-3);
  }
}

.analyze-progress {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 40px 16px;
  text-align: center;

  h4 {
    margin: 0;
    font-size: var(--app-text-md);
  }
  &__desc {
    margin: 0;
    font-size: var(--app-text-xs);
    color: var(--td-text-color-secondary);
  }
}

.analyze-failed {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 14px;
  border: 1px solid var(--td-error-color-3);
  border-radius: var(--app-radius-md);
  background: var(--td-error-color-1);
  color: var(--td-error-color-7);

  h4 {
    margin: 0 0 4px;
    font-size: var(--app-text-sm);
  }
  &__msg {
    margin: 0;
    font-size: var(--app-text-xs);
    white-space: pre-wrap;
    word-break: break-word;
  }
}

.kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 8px;
}

.kpi-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 10px 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);

  &__num {
    font-size: var(--app-text-2xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
    font-variant-numeric: tabular-nums;
  }

  &__label {
    font-size: var(--app-text-xs);
    color: var(--td-text-color-secondary);
  }
}

.preview-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);

  &.is-warning {
    border-color: var(--td-warning-color-3);
    background: var(--td-warning-color-1);
  }

  &__title {
    margin: 0;
    font-size: var(--app-text-sm);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.compact-list {
  margin: 0;
  padding-left: 16px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: var(--app-text-xs);
  max-height: 160px;
  overflow-y: auto;
}

.table-preview-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.table-preview-name {
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.mono-pill {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 1px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
}

.sub-block {
  display: flex;
  flex-direction: column;
  gap: 6px;

  &__label {
    font-size: var(--app-text-xs);
    font-weight: 500;
    color: var(--td-text-color-secondary);
  }
}

.pill-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.dropped-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-error-color-1);
  color: var(--td-error-color-7);
  font-size: var(--app-text-xs);
}

.term-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-1);
  color: var(--td-brand-color-7);
  font-size: var(--app-text-xs);

  &__del {
    border: 0;
    background: transparent;
    color: inherit;
    cursor: pointer;
    padding: 0;
    font-size: var(--app-text-md);
    line-height: 1;
  }
}

.custom-terms-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding-top: 6px;
  border-top: 1px dashed var(--td-component-stroke);
}

.custom-terms-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.diff-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 220px;
  overflow-y: auto;
}

.diff-card {
  padding: 8px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  gap: 6px;

  &__head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: var(--app-text-xs);
  }
}

.diff-field-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: var(--app-text-xs);
}

.diff-field-name {
  font-family: var(--app-font-family-mono);
  color: var(--td-text-color-secondary);
}

.diff-values {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px;
}

.diff-val {
  padding: 4px 6px;
  border-radius: var(--app-radius-xs);
  display: flex;
  flex-direction: column;
  gap: 2px;

  &.is-std {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
  }
  &.is-ext {
    background: var(--td-warning-color-1);
    border: 1px solid var(--td-warning-color-3);
  }
}

.diff-tag {
  font-size: var(--app-text-2xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.section-toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.mini-link-btn {
  border: 0;
  background: transparent;
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  cursor: pointer;
}

.plan-editor-box {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.plan-editor-actions {
  display: flex;
  justify-content: flex-end;
}

.wizard-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--td-component-stroke);
}
</style>
