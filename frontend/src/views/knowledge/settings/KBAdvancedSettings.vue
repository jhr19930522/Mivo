<template>
  <div class="kb-advanced-settings" :class="{ 'kb-advanced-settings--embedded': embedded }">
    <div v-if="!embedded" class="section-header">
      <h2>{{ $t('knowledgeEditor.advanced.title') }}</h2>
      <p class="section-description">{{ $t('knowledgeEditor.advanced.description') }}</p>
    </div>

    <div class="settings-group">
      <!-- Space Indexing Schedule Mode (realtime vs cron batch window, ADR-0006) -->
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.indexSchedule.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.indexSchedule.description') }}</p>
        </div>
        <div class="setting-control">
          <t-radio-group
            v-model="localIndexSchedule.mode"
            variant="default-filled"
            size="small"
            @change="emitIndexSchedule"
          >
            <t-radio-button value="realtime">
              {{ $t('knowledgeEditor.advanced.indexSchedule.modeRealtime') }}
            </t-radio-button>
            <t-radio-button value="cron">
              {{ $t('knowledgeEditor.advanced.indexSchedule.modeCron') }}
            </t-radio-button>
          </t-radio-group>
        </div>
      </div>

      <div v-if="localIndexSchedule.mode === 'cron'" class="subsection">
        <div class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.indexSchedule.cronLabel') }} <span class="required">*</span></label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.indexSchedule.cronDescription') }}</p>
          </div>
          <div class="setting-control index-schedule-cron-control">
            <t-input
              v-model="localIndexSchedule.cronExpr"
              :placeholder="$t('knowledgeEditor.advanced.indexSchedule.cronPlaceholder')"
              :status="cronValidation.valid ? undefined : 'error'"
              :maxlength="64"
              @change="emitIndexSchedule"
            />
            <div class="index-schedule-presets">
              <button
                v-for="preset in INDEX_CRON_PRESETS"
                :key="preset.key"
                type="button"
                class="index-schedule-preset-btn"
                :class="{ active: localIndexSchedule.cronExpr.trim() === preset.expr }"
                @click="applyCronPreset(preset.expr)"
              >
                {{ $t(`knowledgeEditor.advanced.indexSchedule.presets.${preset.key}`) }}
              </button>
            </div>
            <p v-if="!cronValidation.valid" class="index-schedule-error">
              {{
                cronValidation.reason === 'required'
                  ? $t('knowledgeEditor.advanced.indexSchedule.cronRequired')
                  : $t('knowledgeEditor.advanced.indexSchedule.cronInvalid')
              }}
            </p>
          </div>
        </div>
      </div>

      <!-- Question Generation feature (hidden in Mivo workbench-only mode) -->
      <template v-if="!workbenchOnly && ragEnabled !== false">
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.questionGeneration.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.questionGeneration.description') }}</p>
        </div>
        <div class="setting-control">
          <t-switch
            v-model="localQuestionGeneration.enabled"
            @change="handleQuestionGenerationToggle"
            size="medium"
          />
        </div>
      </div>

      <!-- Question Generation configuration -->
      <div v-if="localQuestionGeneration.enabled" class="subsection">
        <div class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.questionGeneration.modelLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.questionGeneration.modelDescription') }}</p>
          </div>
          <div class="setting-control">
            <ModelSelector
              model-type="KnowledgeQA"
              :selected-model-id="localQuestionGeneration.modelId || ''"
              :all-models="allModels"
              clearable
              :placeholder="$t('knowledgeEditor.advanced.questionGeneration.modelPlaceholder')"
              @update:selected-model-id="(value: string) => { localQuestionGeneration.modelId = value; handleQuestionGenerationChange() }"
            />
          </div>
        </div>
        <div class="setting-row">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.questionGeneration.countLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.questionGeneration.countDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-input-number
              v-model="localQuestionGeneration.questionCount"
              :min="1"
              :max="10"
              :step="1"
              theme="normal"
              @change="handleQuestionGenerationChange"
              style="width: 120px;"
            />
          </div>
        </div>
        <div class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.questionGeneration.instructionsLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.questionGeneration.instructionsDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-textarea
              v-model="localQuestionGeneration.customInstructions"
              :placeholder="$t('knowledgeEditor.advanced.questionGeneration.instructionsPlaceholder')"
              :maxlength="4000"
              :autosize="{ minRows: 3, maxRows: 8 }"
              @change="handleQuestionGenerationChange"
            />
          </div>
        </div>
      </div>
      </template>

      <div class="setting-row" data-testid="space-regulation-mode-setting">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.regulation.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.regulation.description') }}</p>
          <p v-if="!canManage" class="hint regulation-admin-hint">
            {{ $t('knowledgeEditor.advanced.regulation.adminOnlyHint') }}
          </p>
        </div>
        <div class="setting-control">
          <t-tooltip
            v-if="!canManage"
            :content="$t('knowledgeEditor.advanced.regulation.adminOnlyHint')"
            placement="top"
          >
            <span>
              <t-switch
                :value="localRegulation.enabled"
                :disabled="true"
                size="medium"
                data-testid="space-regulation-mode-switch"
              />
            </span>
          </t-tooltip>
          <t-switch
            v-else
            :value="localRegulation.enabled"
            size="medium"
            data-testid="space-regulation-mode-switch"
            @change="handleRegulationToggle"
          />
        </div>
      </div>

      <div v-if="localRegulation.enabled" class="subsection">
        <p class="auto-tag-policy-note">
          {{ $t('knowledgeEditor.advanced.regulation.enabledPolicyHint') }}
        </p>
      </div>

      <SpaceReportingBasisSettings
        :kb-id="kbId"
        :is-edit-mode="isEditMode"
        :reporting-basis-config="reportingBasisConfig"
        :can-manage="canManage"
        :can-manage-source-bank="canManageSourceBank"
        @update:reporting-basis-config="(value) => emit('update:reportingBasisConfig', value)"
      />

      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.autoTag.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.autoTag.description') }}</p>
        </div>
        <div class="setting-control">
          <t-switch
            :value="localAutoTag.enabled"
            size="medium"
            @change="handleAutoTagToggle"
          />
        </div>
      </div>

      <div v-if="localAutoTag.enabled" class="subsection">
        <p v-if="workbenchOnly" class="auto-tag-policy-note">
          {{ $t('knowledgeEditor.advanced.autoTag.mivoPolicyHint') }}
        </p>
        <div v-if="!workbenchOnly" class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.autoTag.modelLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.autoTag.modelDescription') }}</p>
          </div>
          <div class="setting-control">
            <ModelSelector
              model-type="KnowledgeQA"
              :selected-model-id="localAutoTag.modelId"
              :all-models="allModels"
              clearable
              :placeholder="$t('knowledgeEditor.advanced.autoTag.modelPlaceholder')"
              @update:selected-model-id="(value: string) => { localAutoTag.modelId = value; emitAutoTag() }"
            />
          </div>
        </div>
        <div class="setting-row">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.autoTag.maxTagsLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.autoTag.maxTagsDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-input-number
              v-model="localAutoTag.maxTags"
              :min="1"
              :max="10"
              :step="1"
              theme="normal"
              style="width: 120px;"
              @change="emitAutoTag"
            />
          </div>
        </div>
        <div v-if="!workbenchOnly" class="setting-row">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.autoTag.skipIfTaggedLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.autoTag.skipIfTaggedDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-switch v-model="localAutoTag.skipIfTagged" size="medium" @change="emitAutoTag" />
          </div>
        </div>
      </div>

      <template v-if="!workbenchOnly">
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.profile.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.profile.description') }}</p>
        </div>
        <div class="setting-control">
          <t-switch v-model="localProfile.enabled" size="medium" @change="emitProfile" />
        </div>
      </div>

      <div v-if="localProfile.enabled" class="subsection">
        <div class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.profile.modelLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.profile.modelDescription') }}</p>
          </div>
          <div class="setting-control">
            <ModelSelector
              model-type="KnowledgeQA"
              :selected-model-id="localProfile.modelId"
              :all-models="allModels"
              clearable
              :placeholder="$t('knowledgeEditor.advanced.profile.modelPlaceholder')"
              @update:selected-model-id="(value: string) => { localProfile.modelId = value; emitProfile() }"
            />
          </div>
        </div>
        <div class="setting-row setting-row-vertical">
          <div class="setting-info">
            <label>{{ $t('knowledgeEditor.advanced.profile.instructionsLabel') }}</label>
            <p class="desc">{{ $t('knowledgeEditor.advanced.profile.instructionsDescription') }}</p>
          </div>
          <div class="setting-control">
            <t-textarea
              v-model="localProfile.customInstructions"
              :placeholder="$t('knowledgeEditor.advanced.profile.instructionsPlaceholder')"
              :maxlength="2000"
              :autosize="{ minRows: 2, maxRows: 6 }"
              @change="emitProfile"
            />
          </div>
        </div>
      </div>
      </template>

      <t-dialog
        v-model:visible="autoTagComplianceVisible"
        :header="$t('knowledgeEditor.advanced.autoTag.complianceDialogTitle')"
        :confirm-btn="{ content: $t('knowledgeEditor.advanced.autoTag.complianceConfirm'), theme: 'primary' }"
        :cancel-btn="{ content: $t('common.cancel') }"
        :close-on-overlay-click="false"
        @confirm="confirmAutoTagEnable"
        @cancel="cancelAutoTagEnable"
        @close="cancelAutoTagEnable"
      >
        <div class="auto-tag-compliance-notice">
          <p>{{ $t('knowledgeEditor.advanced.autoTag.complianceNoticeSummary') }}</p>
          <ul>
            <li>{{ $t('knowledgeEditor.advanced.autoTag.complianceBulletPayload') }}</li>
            <li>{{ $t('knowledgeEditor.advanced.autoTag.complianceBulletBackfill') }}</li>
            <li>{{ $t('knowledgeEditor.advanced.autoTag.complianceBulletUnionMerge') }}</li>
          </ul>
        </div>
      </t-dialog>

      <div class="setting-row setting-row-vertical">
        <div class="setting-info">
          <label>{{ $t('knowledgeEditor.advanced.tableMetadataInstructions.label') }}</label>
          <p class="desc">{{ $t('knowledgeEditor.advanced.tableMetadataInstructions.description') }}</p>
        </div>
        <div class="setting-control">
          <t-textarea
            :model-value="tableMetadataInstructions"
            :placeholder="$t('knowledgeEditor.advanced.tableMetadataInstructions.placeholder')"
            :maxlength="4000"
            :autosize="{ minRows: 3, maxRows: 8 }"
            @change="(value: string) => emit('update:tableMetadataInstructions', value)"
          />
        </div>
      </div>

    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ModelSelector from '@/components/ModelSelector.vue'
import { isWorkbenchOnlyMode } from '@/config/mivoMode'
import {
  createDefaultAutoTagConfig,
  shouldPromptAutoTagCompliance,
  type AutoTagConfig,
} from './autoTagSettings'
import { createDefaultRegulationConfig } from '../regulationDisplay'
import type { RegulationConfig } from '@/api/regulation'
import type { ReportingBasisConfig } from '@/api/basis'
import SpaceReportingBasisSettings from './SpaceReportingBasisSettings.vue'
import {
  INDEX_CRON_PRESETS,
  normalizeIndexScheduleMode,
  validateIndexCronExpr,
  type IndexScheduleConfig,
} from './indexSchedule'

interface QuestionGenerationConfig {
  modelId?: string
  enabled: boolean
  questionCount: number
  customInstructions?: string
}

interface ProfileConfig {
  enabled: boolean
  modelId: string
  customInstructions: string
}

interface Props {
  indexSchedule?: IndexScheduleConfig
  questionGeneration?: QuestionGenerationConfig
  autoTag?: AutoTagConfig
  regulationConfig?: RegulationConfig
  reportingBasisConfig?: ReportingBasisConfig | null
  kbId?: string
  isEditMode?: boolean
  canManage?: boolean
  canManageSourceBank?: boolean
  profileConfig?: ProfileConfig
  ragEnabled?: boolean
  allModels?: any[]
  embedded?: boolean
  tableMetadataInstructions?: string
}

const props = withDefaults(defineProps<Props>(), {
  embedded: false,
  canManage: true,
  canManageSourceBank: false,
  isEditMode: false,
  kbId: '',
  reportingBasisConfig: null,
})

const emit = defineEmits<{
  'update:indexSchedule': [value: IndexScheduleConfig]
  'update:questionGeneration': [value: QuestionGenerationConfig]
  'update:autoTag': [value: AutoTagConfig]
  'update:regulationConfig': [value: RegulationConfig]
  'update:reportingBasisConfig': [value: ReportingBasisConfig]
  'update:profileConfig': [value: ProfileConfig]
  'update:tableMetadataInstructions': [value: string]
}>()

const workbenchOnly = isWorkbenchOnlyMode()
const autoTagComplianceVisible = ref(false)

const localIndexSchedule = ref<IndexScheduleConfig>({
  mode: normalizeIndexScheduleMode(props.indexSchedule?.mode),
  cronExpr: props.indexSchedule?.cronExpr || '',
})

watch(() => props.indexSchedule, (newVal) => {
  if (newVal) {
    localIndexSchedule.value = {
      mode: normalizeIndexScheduleMode(newVal.mode),
      cronExpr: newVal.cronExpr || '',
    }
  }
}, { deep: true })

const cronValidation = computed(() =>
  validateIndexCronExpr(localIndexSchedule.value.mode, localIndexSchedule.value.cronExpr)
)

const emitIndexSchedule = () => {
  emit('update:indexSchedule', {
    mode: normalizeIndexScheduleMode(localIndexSchedule.value.mode),
    cronExpr: localIndexSchedule.value.cronExpr.trim(),
  })
}

const applyCronPreset = (expr: string) => {
  localIndexSchedule.value.mode = 'cron'
  localIndexSchedule.value.cronExpr = expr
  emitIndexSchedule()
}

const localProfile = ref<ProfileConfig>(
  props.profileConfig
    ? { ...props.profileConfig }
    : { enabled: false, modelId: '', customInstructions: '' }
)

watch(() => props.profileConfig, (newVal) => {
  if (newVal) localProfile.value = { ...newVal }
}, { deep: true })

const emitProfile = () => {
  emit('update:profileConfig', { ...localProfile.value })
}

const localQuestionGeneration = ref<QuestionGenerationConfig>(
  props.questionGeneration
    ? { ...props.questionGeneration, customInstructions: props.questionGeneration.customInstructions || '' }
    : { enabled: false, questionCount: 3, customInstructions: '' }
)

const localAutoTag = ref<AutoTagConfig>(
  props.autoTag ? { ...createDefaultAutoTagConfig(), ...props.autoTag } : createDefaultAutoTagConfig()
)

const localRegulation = ref<RegulationConfig>(
  props.regulationConfig
    ? { enabled: Boolean(props.regulationConfig.enabled) }
    : createDefaultRegulationConfig()
)

watch(() => props.questionGeneration, (newVal) => {
  if (newVal) {
    localQuestionGeneration.value = { customInstructions: '', ...newVal }
  }
}, { deep: true })

watch(() => props.autoTag, (newVal) => {
  if (newVal) localAutoTag.value = { ...createDefaultAutoTagConfig(), ...newVal }
}, { deep: true })

watch(() => props.regulationConfig, (newVal) => {
  if (newVal) localRegulation.value = { enabled: Boolean(newVal.enabled) }
}, { deep: true })

const handleRegulationToggle = (nextValue: boolean | string | number) => {
  if (!props.canManage) return
  localRegulation.value = { enabled: Boolean(nextValue) }
  emit('update:regulationConfig', { ...localRegulation.value })
}

const emitAutoTag = () => {
  if (!localAutoTag.value.maxTags) localAutoTag.value.maxTags = 3
  localAutoTag.value.maxTags = Math.min(10, Math.max(1, Math.trunc(localAutoTag.value.maxTags)))
  if (workbenchOnly) {
    localAutoTag.value.skipIfTagged = false
  }
  emit('update:autoTag', { ...localAutoTag.value })
}

const handleAutoTagToggle = (nextValue: boolean | string | number) => {
  const nextEnabled = Boolean(nextValue)
  if (shouldPromptAutoTagCompliance(localAutoTag.value.enabled, nextEnabled)) {
    autoTagComplianceVisible.value = true
    return
  }
  localAutoTag.value.enabled = nextEnabled
  emitAutoTag()
}

const confirmAutoTagEnable = () => {
  autoTagComplianceVisible.value = false
  localAutoTag.value.enabled = true
  localAutoTag.value.skipIfTagged = false
  emitAutoTag()
}

const cancelAutoTagEnable = () => {
  autoTagComplianceVisible.value = false
  localAutoTag.value.enabled = false
}

const handleQuestionGenerationToggle = () => {
  if (!localQuestionGeneration.value.enabled) {
    localQuestionGeneration.value.questionCount = 3
  }
  emit('update:questionGeneration', localQuestionGeneration.value)
}

const handleQuestionGenerationChange = () => {
  emit('update:questionGeneration', localQuestionGeneration.value)
}
</script>

<style lang="less" scoped>
.kb-advanced-settings {
  width: 100%;
}

.auto-tag-policy-note {
  margin: 0;
  padding: 12px 0 4px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.auto-tag-compliance-notice {
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  line-height: 1.6;
  p {
    margin: 0 0 10px;
  }
  ul {
    margin: 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    color: var(--td-text-color-secondary);
  }
}

.index-schedule-cron-control {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.index-schedule-presets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.index-schedule-preset-btn {
  padding: 3px 10px;
  border-radius: var(--app-radius-pill);
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }

  &.active {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.index-schedule-error {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-error-color);
}
.section-header {
  margin-bottom: 20px;

  h2 {
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
    margin: 0 0 6px 0;
  }

  .section-description {
    font-size: var(--app-text-base);
    color: var(--td-text-color-secondary);
    margin: 0;
    line-height: 1.5;
  }
}

.settings-group {
  display: flex;
  flex-direction: column;
  gap: 0;
}

.setting-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  padding: 16px 0;
  border-bottom: 1px solid var(--td-component-stroke);

  &:last-child {
    border-bottom: none;
  }
}

.setting-info {
  flex: 0 0 40%;
  max-width: 40%;
  padding-right: 24px;

  label {
    font-size: var(--app-text-lg);
    font-weight: 500;
    color: var(--td-text-color-primary);
    display: block;
    margin-bottom: 4px;
  }

  .desc {
    font-size: var(--app-text-md);
    color: var(--td-text-color-secondary);
    margin: 0;
    line-height: 1.5;
  }

  .hint {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-placeholder);
    margin: 6px 0 0 0;
    line-height: 1.5;
  }
}

.setting-control {
  flex: 0 0 55%;
  max-width: 55%;
  display: flex;
  justify-content: flex-end;
  align-items: center;
}

.setting-row-vertical {
  flex-direction: column;
  gap: 12px;

  .setting-info,
  .setting-control {
    flex: none;
    width: 100%;
    max-width: none;
    padding-right: 0;
  }

  .setting-control {
    display: block;
  }
}

.kb-advanced-settings:not(.kb-advanced-settings--embedded) {
  .setting-row:has(> .setting-control > .t-switch) {
    align-items: center;

    .setting-info {
      flex: 1;
      max-width: none;
    }

    .setting-control {
      flex: none;
      max-width: none;
    }
  }

  .setting-row:has(+ .subsection) {
    border-bottom: none;
    padding-bottom: 12px;
  }

  .subsection {
    margin-bottom: 4px;
    padding: 0 16px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: var(--app-radius-md);

    .setting-row {
      padding: 14px 0;
    }

    .setting-row-vertical {
      gap: 8px;
    }
  }

  .subsection + .setting-row {
    margin-top: 12px;
    border-top: 1px solid var(--td-component-stroke);
  }
}

.required {
  color: var(--td-error-color);
  margin-left: 2px;
  font-weight: 500;
}

.kb-advanced-settings--embedded {
  .setting-row {
    padding: 12px 0;
  }

  .setting-row:has(.t-switch) {
    flex-direction: row;
    align-items: center;
    gap: 16px;

    .setting-info {
      flex: 1;
      min-width: 0;
      max-width: none;
      padding-right: 0;
    }

    .setting-control {
      flex: none;
      align-self: center;
    }
  }

  .subsection .setting-row {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;

    .setting-info {
      flex: none;
      max-width: none;
      padding-right: 0;
    }

    .setting-control {
      align-self: flex-start;
    }
  }

  .subsection {
    margin-top: 0;
    padding: 0;
    border: none;
    background: none;
  }
}

</style>
