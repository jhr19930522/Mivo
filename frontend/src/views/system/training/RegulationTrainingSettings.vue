<template>
  <div class="regulation-training-settings">
    <header class="section-header">
      <div class="section-header__top">
        <h2>{{ t('regulationTraining.title') }}</h2>
        <t-button size="small" variant="outline" :loading="loadingConfig" @click="loadConfig">
          <template #icon><t-icon name="refresh" /></template>
          {{ t('common.refresh') }}
        </t-button>
      </div>
      <p class="section-description">{{ t('regulationTraining.description') }}</p>
    </header>

    <t-tabs v-model="activeTab" class="rt-tabs">
      <t-tab-panel value="overview" :label="t('regulationTraining.tabs.overview')">
        <div class="rt-tab-pane">
          <TrainingOverviewTab
            :config="config"
            :available-models="availableModels"
            @config-updated="onConfigUpdated"
            @exports-updated="exportsList = $event"
            @refresh-config="loadConfig"
          />
        </div>
      </t-tab-panel>

      <t-tab-panel value="samples" :label="t('regulationTraining.tabs.samples')">
        <div v-if="activeTab === 'samples'" class="rt-tab-pane">
          <TrainingSamplesTab @samples-changed="loadConfig" />
        </div>
      </t-tab-panel>

      <t-tab-panel value="golden" :label="t('regulationTraining.tabs.golden')">
        <div v-if="activeTab === 'golden'" class="rt-tab-pane">
          <GoldenDatasetTab @golden-changed="loadConfig" />
        </div>
      </t-tab-panel>

      <t-tab-panel value="models" :label="t('regulationTraining.tabs.models')">
        <div v-if="activeTab === 'models'" class="rt-tab-pane">
          <ModelVersionsTab :exports-list="exportsList" @models-changed="loadConfig" />
        </div>
      </t-tab-panel>
    </t-tabs>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listModels, type ModelConfig } from '@/api/model'
import { getTrainingConfig, type TrainingConfig, type TrainingExport } from '@/api/training'
import TrainingOverviewTab from './TrainingOverviewTab.vue'
import TrainingSamplesTab from './TrainingSamplesTab.vue'
import GoldenDatasetTab from './GoldenDatasetTab.vue'
import ModelVersionsTab from './ModelVersionsTab.vue'
import type { TrainingConsoleTab } from './trainingConsoleState'

const { t } = useI18n()

const activeTab = ref<TrainingConsoleTab>('overview')
const loadingConfig = ref(false)
const config = ref<TrainingConfig | null>(null)
const availableModels = ref<ModelConfig[]>([])
const exportsList = ref<TrainingExport[]>([])

async function loadConfig() {
  loadingConfig.value = true
  try {
    const res = await getTrainingConfig()
    if (res?.data) {
      config.value = res.data
    }
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loadingConfig.value = false
  }
}

async function loadAvailableModels() {
  try {
    const models = await listModels('KnowledgeQA')
    availableModels.value = Array.isArray(models) ? models : []
  } catch {
    availableModels.value = []
  }
}

function onConfigUpdated(next: TrainingConfig) {
  config.value = next
}

onMounted(() => {
  void loadConfig()
  void loadAvailableModels()
})
</script>

<style scoped lang="less">
.regulation-training-settings {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.section-header__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 6px;

  h2 {
    margin: 0;
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.section-description {
  margin: 0;
  font-size: var(--app-text-base);
  color: var(--td-text-color-secondary);
}

.rt-tab-pane {
  padding-top: 16px;
}
</style>
