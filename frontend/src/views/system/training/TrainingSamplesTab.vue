<template>
  <section class="rt-card">
    <div class="rt-card__header">
      <div>
        <h3>{{ t('regulationTraining.samples.title') }}</h3>
        <p class="rt-card__desc">{{ t('regulationTraining.samples.desc') }}</p>
      </div>
      <t-button size="small" variant="outline" :loading="loading" @click="loadSamples">
        <template #icon><t-icon name="refresh" /></template>
        {{ t('common.refresh') }}
      </t-button>
    </div>

    <div class="rt-toolbar">
      <t-select
        v-model="originFilter"
        size="small"
        clearable
        class="rt-toolbar__select"
        :placeholder="t('regulationTraining.samples.filterOrigin')"
        @change="onFilterChange"
      >
        <t-option value="" :label="t('regulationTraining.samples.allOrigins')" />
        <t-option value="synthetic" :label="t('regulationTraining.samples.originSynthetic')" />
        <t-option value="correction" :label="t('regulationTraining.samples.originCorrection')" />
      </t-select>
      <t-select
        v-model="stateFilter"
        size="small"
        clearable
        class="rt-toolbar__select"
        :placeholder="t('regulationTraining.samples.filterState')"
        @change="onFilterChange"
      >
        <t-option value="" :label="t('regulationTraining.samples.allStates')" />
        <t-option value="active" :label="t('regulationTraining.samples.stateActive')" />
        <t-option value="rejected" :label="t('regulationTraining.samples.stateRejected')" />
      </t-select>
      <span class="rt-toolbar__total">
        {{ t('regulationTraining.samples.totalCount', { total }) }}
      </span>
    </div>

    <div v-if="loading" class="rt-state">
      <t-loading size="small" />
      <span>{{ t('common.loading') }}</span>
    </div>
    <div v-else-if="samples.length === 0" class="rt-state">
      <span>{{ t('regulationTraining.samples.empty') }}</span>
    </div>
    <div v-else class="rt-table-wrap">
      <table class="rt-table">
        <thead>
          <tr>
            <th>{{ t('regulationTraining.samples.colQuery') }}</th>
            <th>{{ t('regulationTraining.samples.colPositive') }}</th>
            <th>{{ t('regulationTraining.samples.colNegatives') }}</th>
            <th>{{ t('regulationTraining.samples.colOrigin') }}</th>
            <th>{{ t('regulationTraining.samples.colState') }}</th>
            <th class="rt-table__actions-col">{{ t('regulationTraining.common.actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="sample in samples" :key="sample.id">
            <td class="rt-cell-query">
              <div class="rt-query-text" :title="sample.query">{{ sample.query }}</div>
            </td>
            <td class="rt-cell-positive">
              <div class="rt-clause-ref">
                <code class="rt-code">{{ sample.positive_clause_key }}</code>
                <span class="rt-muted" :title="sample.positive_knowledge_id">{{ sample.positive_knowledge_id }}</span>
              </div>
              <div v-if="sample.positive_text" class="rt-positive-snippet" :title="sample.positive_text">
                {{ sample.positive_text }}
              </div>
            </td>
            <td>
              <t-tag size="small" variant="light">
                {{ formatSampleNegativesCount(sample) }}
              </t-tag>
            </td>
            <td>
              <t-tag
                size="small"
                variant="light"
                :theme="sample.origin === 'correction' ? 'primary' : 'default'"
              >
                {{ sample.origin === 'correction'
                  ? t('regulationTraining.samples.originCorrection')
                  : t('regulationTraining.samples.originSynthetic') }}
              </t-tag>
            </td>
            <td>
              <t-tag
                size="small"
                variant="light"
                :theme="sample.state === 'active' ? 'success' : 'danger'"
              >
                {{ sample.state === 'active'
                  ? t('regulationTraining.samples.stateActive')
                  : t('regulationTraining.samples.stateRejected') }}
              </t-tag>
            </td>
            <td>
              <div class="rt-table__actions">
                <t-button
                  v-if="sample.state === 'active'"
                  size="small"
                  variant="outline"
                  theme="danger"
                  :loading="updatingId === sample.id"
                  @click="toggleSampleState(sample, 'rejected')"
                >
                  {{ t('regulationTraining.samples.rejectBtn') }}
                </t-button>
                <t-button
                  v-else
                  size="small"
                  variant="outline"
                  theme="primary"
                  :loading="updatingId === sample.id"
                  @click="toggleSampleState(sample, 'active')"
                >
                  {{ t('regulationTraining.samples.restoreBtn') }}
                </t-button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="total > pageSize" class="rt-pagination">
      <t-button size="small" variant="outline" :disabled="page <= 1 || loading" @click="goToPage(page - 1)">
        {{ t('regulationTraining.common.prevPage') }}
      </t-button>
      <span class="rt-pagination__info">
        {{ t('regulationTraining.common.pageStatus', { page, totalPages }) }}
      </span>
      <t-button size="small" variant="outline" :disabled="page >= totalPages || loading" @click="goToPage(page + 1)">
        {{ t('regulationTraining.common.nextPage') }}
      </t-button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  listTrainingSamples,
  updateTrainingSampleState,
  type TrainingSample,
  type TrainingSampleOrigin,
  type TrainingSampleState,
} from '@/api/training'
import { formatSampleNegativesCount } from './trainingConsoleState'

const emit = defineEmits<{
  'samples-changed': []
}>()

const { t } = useI18n()

const samples = ref<TrainingSample[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const originFilter = ref<TrainingSampleOrigin | ''>('')
const stateFilter = ref<TrainingSampleState | ''>('')
const loading = ref(false)
const updatingId = ref<string | null>(null)

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

async function loadSamples() {
  loading.value = true
  try {
    const res = await listTrainingSamples({
      origin: originFilter.value || undefined,
      state: stateFilter.value || undefined,
      page: page.value,
      page_size: pageSize,
    })
    samples.value = Array.isArray(res?.data) ? res.data : []
    total.value = typeof res?.total === 'number' ? res.total : samples.value.length
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loading.value = false
  }
}

function onFilterChange() {
  page.value = 1
  void loadSamples()
}

function goToPage(nextPage: number) {
  page.value = Math.max(1, Math.min(totalPages.value, nextPage))
  void loadSamples()
}

async function toggleSampleState(sample: TrainingSample, nextState: TrainingSampleState) {
  updatingId.value = sample.id
  try {
    const res = await updateTrainingSampleState(sample.id, nextState)
    const updated = res?.data
    const idx = samples.value.findIndex((item) => item.id === sample.id)
    if (idx >= 0) {
      samples.value[idx] = updated || { ...sample, state: nextState }
    }
    MessagePlugin.success(
      nextState === 'rejected'
        ? t('regulationTraining.samples.rejectSuccess')
        : t('regulationTraining.samples.restoreSuccess'),
    )
    emit('samples-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    updatingId.value = null
  }
}

onMounted(() => {
  void loadSamples()
})
</script>

<style scoped lang="less">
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

.rt-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.rt-toolbar__select {
  width: 170px;
}

.rt-toolbar__total {
  margin-left: auto;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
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
    vertical-align: top;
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
  width: 96px;
  text-align: right;
}

.rt-table__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}

.rt-cell-query {
  max-width: 260px;
}

.rt-query-text {
  color: var(--td-text-color-primary);
  font-weight: 500;
  line-height: 1.45;
}

.rt-cell-positive {
  max-width: 300px;
}

.rt-clause-ref {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 4px;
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
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rt-positive-snippet {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
}

.rt-pagination {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 4px;
}

.rt-pagination__info {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  font-variant-numeric: tabular-nums;
}
</style>
