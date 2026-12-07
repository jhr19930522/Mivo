<template>
  <section class="rt-card">
    <div class="rt-card__header">
      <div>
        <h3>{{ t('regulationTraining.golden.title') }}</h3>
        <p class="rt-card__desc">{{ t('regulationTraining.golden.desc') }}</p>
      </div>
      <t-button size="small" theme="primary" @click="openCreate">
        <template #icon><t-icon name="add" /></template>
        {{ t('regulationTraining.golden.createBtn') }}
      </t-button>
    </div>

    <div class="rt-toolbar">
      <t-checkbox v-model="trapOnly" @change="loadItems">
        {{ t('regulationTraining.golden.trapOnlyFilter') }}
      </t-checkbox>
      <t-button size="small" variant="outline" :loading="loading" @click="loadItems">
        <template #icon><t-icon name="refresh" /></template>
        {{ t('common.refresh') }}
      </t-button>
    </div>

    <div v-if="loading" class="rt-state">
      <t-loading size="small" />
      <span>{{ t('common.loading') }}</span>
    </div>
    <div v-else-if="items.length === 0" class="rt-state">
      <span>{{ t('regulationTraining.golden.empty') }}</span>
    </div>
    <div v-else class="rt-table-wrap">
      <table class="rt-table">
        <thead>
          <tr>
            <th>{{ t('regulationTraining.golden.colQuery') }}</th>
            <th>{{ t('regulationTraining.golden.colExpected') }}</th>
            <th>{{ t('regulationTraining.golden.colDistractors') }}</th>
            <th>{{ t('regulationTraining.golden.colOrigin') }}</th>
            <th class="rt-table__actions-col">{{ t('regulationTraining.common.actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in items" :key="item.id">
            <td class="rt-cell-query">
              <div class="rt-query-head">
                <t-tag v-if="item.is_trap" size="small" theme="danger" variant="light">
                  {{ t('regulationTraining.golden.trapBadge') }}
                </t-tag>
                <span class="rt-query-text">{{ item.query }}</span>
              </div>
            </td>
            <td>
              <div class="rt-clause-list">
                <span v-for="(refItem, idx) in item.expected || []" :key="`exp-${idx}`" class="rt-clause-chip">
                  <code class="rt-code">{{ refItem.clause_key }}</code>
                  <span class="rt-muted" :title="refItem.knowledge_id">{{ refItem.title || refItem.knowledge_id }}</span>
                </span>
              </div>
            </td>
            <td>
              <div v-if="(item.distractors || []).length > 0" class="rt-clause-list">
                <span v-for="(refItem, idx) in item.distractors || []" :key="`dist-${idx}`" class="rt-clause-chip">
                  <code class="rt-code">{{ refItem.clause_key }}</code>
                  <span class="rt-muted" :title="refItem.knowledge_id">{{ refItem.title || refItem.knowledge_id }}</span>
                </span>
              </div>
              <span v-else class="rt-muted">—</span>
            </td>
            <td>
              <t-tag size="small" variant="light" :theme="item.origin === 'correction' ? 'primary' : 'default'">
                {{ item.origin === 'correction'
                  ? t('regulationTraining.golden.originCorrection')
                  : t('regulationTraining.golden.originManual') }}
              </t-tag>
            </td>
            <td>
              <div class="rt-table__actions">
                <t-button
                  shape="square"
                  variant="text"
                  size="small"
                  :title="t('common.edit')"
                  @click="openEdit(item)"
                >
                  <t-icon name="edit" />
                </t-button>
                <t-popconfirm
                  :content="t('regulationTraining.golden.deleteConfirm')"
                  :confirm-btn="{ content: t('common.delete'), theme: 'danger' }"
                  :cancel-btn="{ content: t('common.cancel') }"
                  placement="bottom-right"
                  @confirm="handleDelete(item)"
                >
                  <t-button
                    shape="square"
                    variant="text"
                    theme="danger"
                    size="small"
                    :title="t('common.delete')"
                  >
                    <t-icon name="delete" />
                  </t-button>
                </t-popconfirm>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <SettingDrawer
      :visible="drawerVisible"
      :title="editingItem ? t('regulationTraining.golden.editTitle') : t('regulationTraining.golden.createBtn')"
      :description="t('regulationTraining.golden.drawerDesc')"
      icon="check-circle"
      width="560px"
      :min-width="440"
      :max-width="760"
      storage-key="setting-drawer:width:regulation-golden-item"
      :close-on-overlay-click="false"
      :confirm-text="t('common.save')"
      :confirm-loading="saving"
      @update:visible="drawerVisible = $event"
      @confirm="handleSave"
    >
      <div class="rt-drawer-form">
        <div class="rt-field">
          <label>{{ t('regulationTraining.golden.colQuery') }} *</label>
          <t-textarea
            v-model="form.query"
            :autosize="{ minRows: 2, maxRows: 5 }"
            :placeholder="t('regulationTraining.golden.queryPlaceholder')"
          />
        </div>

        <div class="rt-drawer-flags">
          <t-checkbox v-model="form.isTrap">
            {{ t('regulationTraining.golden.isTrapLabel') }}
          </t-checkbox>
          <t-select v-model="form.origin" size="small" class="rt-origin-select">
            <t-option value="manual" :label="t('regulationTraining.golden.originManual')" />
            <t-option value="correction" :label="t('regulationTraining.golden.originCorrection')" />
          </t-select>
        </div>

        <div class="rt-clause-editor">
          <div class="rt-clause-editor__head">
            <label>{{ t('regulationTraining.golden.colExpected') }} *</label>
            <t-button size="small" variant="text" theme="primary" @click="addRow('expected')">
              <template #icon><t-icon name="add" /></template>
              {{ t('regulationTraining.golden.addClauseRow') }}
            </t-button>
          </div>
          <div v-for="(row, idx) in form.expected" :key="`e-${idx}`" class="rt-clause-row">
            <t-input
              v-model="row.knowledge_id"
              size="small"
              :placeholder="t('regulationTraining.golden.docIdPlaceholder')"
            />
            <t-input
              v-model="row.clause_key"
              size="small"
              :placeholder="t('regulationTraining.golden.clauseKeyPlaceholder')"
            />
            <t-input
              v-model="row.title"
              size="small"
              :placeholder="t('regulationTraining.golden.clauseTitlePlaceholder')"
            />
            <t-button
              shape="square"
              size="small"
              variant="text"
              theme="danger"
              :disabled="form.expected.length <= 1"
              @click="removeRow('expected', idx)"
            >
              <t-icon name="delete" />
            </t-button>
          </div>
        </div>

        <div class="rt-clause-editor">
          <div class="rt-clause-editor__head">
            <label>{{ t('regulationTraining.golden.colDistractors') }}</label>
            <t-button size="small" variant="text" theme="primary" @click="addRow('distractors')">
              <template #icon><t-icon name="add" /></template>
              {{ t('regulationTraining.golden.addClauseRow') }}
            </t-button>
          </div>
          <div v-if="form.distractors.length === 0" class="rt-muted">
            {{ t('regulationTraining.golden.distractorsEmptyHint') }}
          </div>
          <div v-for="(row, idx) in form.distractors" :key="`d-${idx}`" class="rt-clause-row">
            <t-input
              v-model="row.knowledge_id"
              size="small"
              :placeholder="t('regulationTraining.golden.docIdPlaceholder')"
            />
            <t-input
              v-model="row.clause_key"
              size="small"
              :placeholder="t('regulationTraining.golden.clauseKeyPlaceholder')"
            />
            <t-input
              v-model="row.title"
              size="small"
              :placeholder="t('regulationTraining.golden.clauseTitlePlaceholder')"
            />
            <t-button
              shape="square"
              size="small"
              variant="text"
              theme="danger"
              @click="removeRow('distractors', idx)"
            >
              <t-icon name="delete" />
            </t-button>
          </div>
        </div>
      </div>
    </SettingDrawer>
  </section>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import {
  createGoldenItem,
  deleteGoldenItem,
  listGoldenItems,
  updateGoldenItem,
  type GoldenItem,
  type GoldenItemOrigin,
} from '@/api/training'
import {
  createEmptyClauseRefRow,
  toClauseRefRows,
  validateGoldenItemForm,
  type ClauseRefFormRow,
} from './trainingConsoleState'

const emit = defineEmits<{
  'golden-changed': []
}>()

const { t } = useI18n()

const items = ref<GoldenItem[]>([])
const loading = ref(false)
const trapOnly = ref(false)

const drawerVisible = ref(false)
const saving = ref(false)
const editingItem = ref<GoldenItem | null>(null)
const form = reactive<{
  query: string
  isTrap: boolean
  origin: GoldenItemOrigin
  expected: ClauseRefFormRow[]
  distractors: ClauseRefFormRow[]
}>({
  query: '',
  isTrap: false,
  origin: 'manual',
  expected: [createEmptyClauseRefRow()],
  distractors: [],
})

async function loadItems() {
  loading.value = true
  try {
    const res = await listGoldenItems(trapOnly.value)
    items.value = Array.isArray(res?.data) ? res.data : []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingItem.value = null
  form.query = ''
  form.isTrap = false
  form.origin = 'manual'
  form.expected = [createEmptyClauseRefRow()]
  form.distractors = []
  drawerVisible.value = true
}

function openEdit(item: GoldenItem) {
  editingItem.value = item
  form.query = item.query || ''
  form.isTrap = Boolean(item.is_trap)
  form.origin = item.origin === 'correction' ? 'correction' : 'manual'
  form.expected = toClauseRefRows(item.expected, true)
  form.distractors = toClauseRefRows(item.distractors, false)
  drawerVisible.value = true
}

function addRow(target: 'expected' | 'distractors') {
  form[target].push(createEmptyClauseRefRow())
}

function removeRow(target: 'expected' | 'distractors', index: number) {
  form[target].splice(index, 1)
}

async function handleSave() {
  const checked = validateGoldenItemForm(form)
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }
  saving.value = true
  try {
    if (editingItem.value) {
      await updateGoldenItem(editingItem.value.id, checked.payload)
      MessagePlugin.success(t('regulationTraining.golden.updateSuccess'))
    } else {
      await createGoldenItem(checked.payload)
      MessagePlugin.success(t('regulationTraining.golden.createSuccess'))
    }
    drawerVisible.value = false
    await loadItems()
    emit('golden-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    saving.value = false
  }
}

async function handleDelete(item: GoldenItem) {
  try {
    await deleteGoldenItem(item.id)
    MessagePlugin.success(t('regulationTraining.golden.deleteSuccess'))
    await loadItems()
    emit('golden-changed')
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  }
}

onMounted(() => {
  void loadItems()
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
  justify-content: space-between;
  gap: 12px;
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
  width: 88px;
  text-align: right;
}

.rt-table__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
}

.rt-cell-query {
  max-width: 280px;
}

.rt-query-head {
  display: flex;
  align-items: flex-start;
  gap: 6px;
}

.rt-query-text {
  color: var(--td-text-color-primary);
  font-weight: 500;
  line-height: 1.45;
}

.rt-clause-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.rt-clause-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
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

.rt-drawer-form {
  display: flex;
  flex-direction: column;
  gap: 16px;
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

.rt-drawer-flags {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.rt-origin-select {
  width: 150px;
}

.rt-clause-editor {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.rt-clause-editor__head {
  display: flex;
  align-items: center;
  justify-content: space-between;

  label {
    font-size: var(--app-text-sm);
    font-weight: 500;
    color: var(--td-text-color-primary);
  }
}

.rt-clause-row {
  display: grid;
  grid-template-columns: 1fr 1fr 1fr 28px;
  gap: 6px;
  align-items: center;
}
</style>
