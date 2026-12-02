<template>
  <div class="kb-advanced-settings" :class="{ 'kb-advanced-settings--embedded': embedded }">
    <div v-if="!embedded" class="section-header">
      <h2>{{ $t('knowledgeEditor.advanced.title') }}</h2>
      <p class="section-description">{{ $t('knowledgeEditor.advanced.description') }}</p>
    </div>

    <div class="settings-group">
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
import { ref, watch } from 'vue'
import ModelSelector from '@/components/ModelSelector.vue'
import { isWorkbenchOnlyMode } from '@/config/mivoMode'
import {
  createDefaultAutoTagConfig,
  shouldPromptAutoTagCompliance,
  type AutoTagConfig,
} from './autoTagSettings'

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
  questionGeneration?: QuestionGenerationConfig
  autoTag?: AutoTagConfig
  profileConfig?: ProfileConfig
  ragEnabled?: boolean
  allModels?: any[]
  embedded?: boolean
  tableMetadataInstructions?: string
}

const props = withDefaults(defineProps<Props>(), {
  embedded: false,
})

const emit = defineEmits<{
  'update:questionGeneration': [value: QuestionGenerationConfig]
  'update:autoTag': [value: AutoTagConfig]
  'update:profileConfig': [value: ProfileConfig]
  'update:tableMetadataInstructions': [value: string]
}>()

const workbenchOnly = isWorkbenchOnlyMode()
const autoTagComplianceVisible = ref(false)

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

watch(() => props.questionGeneration, (newVal) => {
  if (newVal) {
    localQuestionGeneration.value = { customInstructions: '', ...newVal }
  }
}, { deep: true })

watch(() => props.autoTag, (newVal) => {
  if (newVal) localAutoTag.value = { ...createDefaultAutoTagConfig(), ...newVal }
}, { deep: true })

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
