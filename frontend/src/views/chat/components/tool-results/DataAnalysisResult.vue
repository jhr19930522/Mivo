<template>
  <div class="data-analysis-result" data-testid="data-analysis-result">
    <div class="da-toolbar">
      <div class="da-stats">
        <span class="da-chip" data-testid="da-row-count">
          {{ $t('basis.toolResult.dataAnalysisRows', { count: totalRowCount }) }}
        </span>
        <span class="da-chip">
          {{ $t('basis.toolResult.dataAnalysisCols', { count: columns.length }) }}
        </span>
        <span v-if="filterQuery.trim()" class="da-chip is-brand">
          {{ $t('basis.toolResult.dataAnalysisFiltered', { count: filteredRows.length }) }}
        </span>
      </div>

      <div class="da-actions">
        <t-input
          v-model="filterQuery"
          size="small"
          clearable
          class="da-search-input"
          :placeholder="$t('basis.toolResult.dataAnalysisFilterPlaceholder')"
          data-testid="da-filter-input"
        />
        <button
          v-if="data.query"
          type="button"
          class="action-button"
          data-testid="da-toggle-sql"
          @click="showSql = !showSql"
        >
          {{ showSql ? $t('basis.toolResult.hideSql') : $t('basis.toolResult.showSql') }}
        </button>
      </div>
    </div>

    <pre v-if="showSql && data.query" class="code-block da-sql" data-testid="da-sql-block">{{
      data.query
    }}</pre>

    <div
      v-if="data.warnings && data.warnings.length > 0"
      class="da-warnings"
      data-testid="da-warnings"
    >
      <div v-for="(warn, idx) in data.warnings" :key="idx" class="da-warning-item">
        <t-icon name="error-circle" size="13px" />
        <span>{{ warn }}</span>
      </div>
    </div>

    <div v-if="columns.length > 0 && filteredRows.length > 0" class="da-table-wrap">
      <table class="da-table" data-testid="da-table">
        <thead>
          <tr>
            <th class="col-idx">#</th>
            <th v-for="col in columns" :key="col">{{ col }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, idx) in pagedRows" :key="pageOffset + idx">
            <td class="col-idx">{{ pageOffset + idx + 1 }}</td>
            <td v-for="col in columns" :key="col" :title="formatCell(row[col])">
              {{ formatCell(row[col]) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-else class="empty-state" data-testid="da-empty">
      {{ $t('basis.toolResult.dataAnalysisEmpty') }}
    </div>

    <div v-if="totalPages > 1" class="da-pagination" data-testid="da-pagination">
      <span class="da-page-info">
        {{
          $t('basis.toolResult.dataAnalysisPageInfo', {
            page: currentPage,
            total: totalPages,
          })
        }}
      </span>
      <div class="da-page-buttons">
        <button
          type="button"
          class="action-button"
          :disabled="currentPage <= 1"
          data-testid="da-prev-page"
          @click="currentPage = Math.max(1, currentPage - 1)"
        >
          {{ $t('basis.toolResult.prevPage') }}
        </button>
        <button
          type="button"
          class="action-button"
          :disabled="currentPage >= totalPages"
          data-testid="da-next-page"
          @click="currentPage = Math.min(totalPages, currentPage + 1)"
        >
          {{ $t('basis.toolResult.nextPage') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { DataAnalysisData } from '@/types/tool-results'

const PAGE_SIZE = 20

const props = defineProps<{
  data: DataAnalysisData
}>()

const filterQuery = ref('')
const currentPage = ref(1)
const showSql = ref(false)

const allRows = computed(() => (Array.isArray(props.data?.rows) ? props.data.rows : []))

const totalRowCount = computed(() =>
  typeof props.data?.row_count === 'number' ? props.data.row_count : allRows.value.length,
)

const columns = computed<string[]>(() => {
  if (Array.isArray(props.data?.columns) && props.data.columns.length > 0) {
    return props.data.columns
  }
  const seen = new Set<string>()
  const derived: string[] = []
  for (const row of allRows.value.slice(0, 50)) {
    if (!row || typeof row !== 'object') continue
    for (const key of Object.keys(row)) {
      if (!seen.has(key)) {
        seen.add(key)
        derived.push(key)
      }
    }
  }
  return derived
})

const formatCell = (value: unknown): string => {
  if (value === null || value === undefined) return ''
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value)
    } catch {
      return String(value)
    }
  }
  return String(value)
}

const filteredRows = computed(() => {
  const q = filterQuery.value.trim().toLowerCase()
  if (!q) return allRows.value
  return allRows.value.filter((row) =>
    columns.value.some((col) => formatCell(row?.[col]).toLowerCase().includes(q)),
  )
})

const totalPages = computed(() => Math.max(1, Math.ceil(filteredRows.value.length / PAGE_SIZE)))

watch([filterQuery, () => props.data?.rows], () => {
  currentPage.value = 1
})

const pageOffset = computed(() => (currentPage.value - 1) * PAGE_SIZE)

const pagedRows = computed(() =>
  filteredRows.value.slice(pageOffset.value, pageOffset.value + PAGE_SIZE),
)
</script>

<style lang="less" scoped>
@import './tool-results.less';

.data-analysis-result {
  display: flex;
  flex-direction: column;
  gap: 8px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
}

.da-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.da-stats,
.da-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.da-chip {
  font-size: var(--app-text-xs);
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-variant-numeric: tabular-nums;

  &.is-brand {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
  }
}

.da-search-input {
  width: 180px;
}

.da-sql {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
}

.da-warnings {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 10px;
  border: 1px solid var(--td-warning-color-3);
  border-radius: var(--app-radius-xs);
  background: var(--td-warning-color-1);
  color: var(--td-warning-color-7);
  font-size: var(--app-text-xs);
}

.da-warning-item {
  display: flex;
  align-items: center;
  gap: 6px;
}

.da-table-wrap {
  overflow-x: auto;
  max-height: 420px;
  overflow-y: auto;
  border: 1px solid @card-border;
  border-radius: @card-radius;
  background: @card-bg;
}

.da-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--app-text-xs);

  thead th {
    position: sticky;
    top: 0;
    z-index: 1;
    padding: 8px 10px;
    text-align: left;
    font-weight: 600;
    background: var(--td-bg-color-secondarycontainer);
    border-bottom: 1px solid @card-border;
    white-space: nowrap;
  }

  tbody td {
    padding: 7px 10px;
    border-bottom: 1px solid @card-border;
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  tbody tr:hover {
    background: var(--td-bg-color-secondarycontainer);
  }

  tbody tr:last-child td {
    border-bottom: none;
  }

  .col-idx {
    width: 44px;
    color: var(--td-text-color-placeholder);
    font-variant-numeric: tabular-nums;
  }
}

.da-pagination {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.da-page-buttons {
  display: flex;
  align-items: center;
  gap: 6px;
}
</style>
