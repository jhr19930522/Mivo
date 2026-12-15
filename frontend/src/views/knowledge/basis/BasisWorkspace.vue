<template>
  <div class="basis-workspace" data-testid="basis-workspace">
    <!-- Left Sidebar: System Version -> Reporting Tables Tree -->
    <aside class="basis-sidebar">
      <div class="basis-sidebar__header">
        <span class="basis-sidebar__title">{{ $t('basis.workspace.treeTitle') }}</span>
        <div class="basis-sidebar__actions">
          <t-button
            variant="text"
            size="small"
            :loading="treeLoading"
            :title="$t('basis.workspace.refresh')"
            @click="loadTree"
          >
            <t-icon name="refresh" size="14px" />
          </t-button>
          <t-button
            v-if="canImport"
            theme="primary"
            size="small"
            data-testid="basis-open-import-btn"
            @click="importWizardVisible = true"
          >
            {{ $t('basis.workspace.importAction') }}
          </t-button>
        </div>
      </div>

      <div class="basis-sidebar__search">
        <t-input
          v-model="treeKeyword"
          size="small"
          clearable
          :placeholder="$t('basis.workspace.searchTreePlaceholder')"
          data-testid="basis-tree-search"
        />
      </div>

      <div v-if="treeLoading && !treeNodes.length" class="basis-sidebar__state">
        <t-loading size="small" />
        <span>{{ $t('basis.workspace.loadingTree') }}</span>
      </div>

      <div v-else-if="!filteredTree.length" class="basis-sidebar__empty">
        <p>{{ $t('basis.workspace.emptyTree') }}</p>
        <t-button
          v-if="canImport"
          theme="primary"
          variant="outline"
          size="small"
          @click="importWizardVisible = true"
        >
          {{ $t('basis.workspace.importFirstAction') }}
        </t-button>
      </div>

      <div v-else class="basis-tree">
        <div
          v-for="node in filteredTree"
          :key="node.version.id"
          class="tree-version-group"
        >
          <button
            type="button"
            class="tree-version-header"
            @click="toggleVersionCollapsed(node.version.id)"
          >
            <t-icon
              :name="collapsedVersions[node.version.id] ? 'chevron-right' : 'chevron-down'"
              size="14px"
            />
            <span class="tree-version-label">{{ node.version.version_label }}</span>
            <span
              v-if="node.version.pending_verification"
              class="status-pill is-warn"
            >
              {{ $t('basis.matrix.pendingVerificationBadge') }}
            </span>
            <span class="tree-version-count">{{ node.tables.length }}</span>
          </button>

          <ul v-if="!collapsedVersions[node.version.id]" class="tree-table-list">
            <li
              v-for="entry in node.tables"
              :key="entry.table.id"
              class="tree-table-item"
              :class="{ 'is-active': selectedTableId === entry.table.id }"
              :data-tree-table-id="entry.table.id"
              @click="selectTable(entry.table.id)"
            >
              <div class="tree-table-main">
                <span class="tree-table-name" :title="entry.table.name">{{ entry.table.name }}</span>
                <span v-if="entry.table.code" class="tree-table-code">{{ entry.table.code }}</span>
              </div>
              <div v-if="entry.bank_basis_status" class="tree-table-pills">
                <span
                  v-if="entry.bank_basis_status.latest_published"
                  class="status-pill is-published"
                >
                  v{{ entry.bank_basis_status.latest_published.version_no }}
                </span>
                <span
                  v-if="entry.bank_basis_status.has_draft"
                  class="status-pill is-draft"
                >
                  {{ $t('basis.workspace.draftBadge') }}
                </span>
                <span v-if="entry.segment_count" class="status-pill">
                  {{ $t('basis.workspace.segmentPill', { count: entry.segment_count }) }}
                </span>
              </div>
            </li>
          </ul>
        </div>
      </div>
    </aside>

    <!-- Right Main Area: Toolbar + Draft Banner + Matrix -->
    <main class="basis-main">
      <div v-if="!selectedTableId" class="basis-main__placeholder">
        <span>{{ $t('basis.workspace.selectTableHint') }}</span>
      </div>

      <template v-else>
        <!-- Top Toolbar -->
        <header class="basis-toolbar">
          <div class="basis-toolbar__title-block">
            <h3 class="table-title">{{ activeMatrix?.table?.name || '-' }}</h3>
            <span v-if="activeMatrix?.table?.code" class="meta-code">
              {{ activeMatrix.table.code }}
            </span>
            <span v-if="activeMatrix?.version?.version_label" class="status-pill">
              {{ activeMatrix.version.version_label }}
            </span>
            <span v-if="activeMatrix?.table?.frequency" class="status-pill">
              {{ activeMatrix.table.frequency }}
            </span>
            <span v-if="activeMatrix?.table?.load_type" class="status-pill">
              {{ activeMatrix.table.load_type }}
            </span>
          </div>

          <div class="basis-toolbar__controls">
            <template v-if="isBankSpace">
              <label class="toolbar-control">
                <span class="toolbar-label">{{ $t('basis.workspace.periodLabel') }}</span>
                <t-input
                  v-model="selectedPeriod"
                  size="small"
                  class="period-input"
                  :placeholder="$t('basis.workspace.periodPlaceholder')"
                  clearable
                  @enter="handlePeriodChange"
                  @clear="handlePeriodChange"
                  @blur="handlePeriodChange"
                />
              </label>

              <t-select
                v-if="versions.length > 0"
                :value="selectedVersionNo ?? undefined"
                size="small"
                class="version-select"
                :placeholder="$t('basis.workspace.versionSelectPlaceholder')"
                clearable
                @change="handleVersionSelect"
              >
                <t-option
                  v-for="ver in versions"
                  :key="ver.id"
                  :value="ver.version_no"
                  :label="formatVersionOption(ver)"
                />
              </t-select>

              <t-button
                v-if="canEdit && !activeMatrix?.bank_basis_status?.has_draft"
                variant="outline"
                size="small"
                :loading="creatingDraft"
                data-testid="basis-create-draft-btn"
                @click="handleCreateDraft"
              >
                {{ $t('basis.workspace.createDraftAction') }}
              </t-button>

              <t-button
                v-else-if="
                  activeMatrix?.bank_basis_status?.has_draft &&
                  activeMatrix?.bank_basis?.status !== 'draft'
                "
                variant="outline"
                size="small"
                @click="switchToDraftVersion"
              >
                {{ $t('basis.workspace.switchToDraftAction') }}
              </t-button>

              <t-button
                v-if="isDraftEditable && canPublish"
                theme="primary"
                size="small"
                data-testid="basis-publish-btn"
                @click="publishDialogVisible = true"
              >
                {{ $t('basis.workspace.publishAction') }}
              </t-button>
            </template>

            <t-button
              variant="outline"
              size="small"
              :loading="exporting"
              data-testid="basis-export-btn"
              @click="handleExportWide"
            >
              <t-icon name="download" size="14px" />
              <span>{{ $t('basis.workspace.exportAction') }}</span>
            </t-button>
          </div>
        </header>

        <!-- Draft Mode Banner -->
        <div
          v-if="activeMatrix?.bank_basis?.status === 'draft'"
          class="draft-banner"
          data-testid="basis-draft-banner"
        >
          <div class="draft-banner__info">
            <t-icon name="edit" size="14px" />
            <span>
              {{
                $t('basis.workspace.draftBannerText', {
                  version: activeMatrix.bank_basis.version_no,
                })
              }}
            </span>
          </div>
          <div class="draft-banner__actions">
            <t-button
              v-if="isDraftEditable"
              variant="outline"
              size="small"
              @click="openCreateSegment"
            >
              {{ $t('basis.matrix.addSegment') }}
            </t-button>
          </div>
        </div>

        <!-- Matrix Body -->
        <div class="basis-main__body">
          <BasisMatrix
            :items="activeMatrix?.items ?? []"
            :segments="activeMatrix?.segments ?? []"
            :mappings="activeMatrix?.mappings ?? []"
            :standard-readable="activeMatrix?.standard_readable ?? true"
            :editable="isDraftEditable"
            :selected-cell="selectedCell"
            :loading="matrixLoading"
            @select-cell="handleSelectCell"
            @select-item="handleSelectItem"
            @edit-segment="openEditSegment"
            @add-segment="openCreateSegment"
          />
        </div>
      </template>
    </main>

    <!-- Drawers & Dialogs -->
    <MappingDrawer
      v-model:visible="mappingDrawerVisible"
      :item="drawerItem"
      :segment="drawerSegment"
      :mapping="drawerMapping"
      :correspondences="activeMatrix?.correspondences ?? []"
      :standard-readable="activeMatrix?.standard_readable ?? true"
      :editable="isDraftEditable"
      :saving="savingMapping"
      @save="handleSaveMapping"
      @jump-anchor="handleJumpAnchor"
    />

    <SegmentEditor
      v-model:visible="segmentEditorVisible"
      :segment="editingSegment"
      :next-seq="(activeMatrix?.segments?.length ?? 0) + 1"
      :saving="savingSegment"
      :deleting="deletingSegment"
      @save="handleSaveSegment"
      @delete="handleDeleteSegment"
    />

    <PublishDialog
      v-model:visible="publishDialogVisible"
      :table-name="activeMatrix?.table?.name"
      :draft-version-no="activeMatrix?.bank_basis?.version_no"
      :publishing="publishing"
      @confirm="handlePublishDraft"
    />

    <ImportWizard
      v-model:visible="importWizardVisible"
      :kb-id="kbId"
      :default-target="basisRole"
      :can-import-standard="canPublish && !isBankSpace"
      :can-import-bank="canEdit && isBankSpace"
      :documents="documents"
      @applied="handleImportApplied"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  createBasisDraft,
  deleteBasisSegment,
  exportBasisTableWide,
  getBasisTableMatrix,
  getBasisTree,
  listBasisTableVersions,
  publishBasisDraft,
  upsertBasisMapping,
  upsertBasisSegment,
  type BankBasis,
  type BasisSegment,
  type BasisSourceAnchor,
  type ItemMapping,
  type ReportingBasisRole,
  type ReportingBasisTableMatrix,
  type ReportingBasisTreeNode,
  type ReportingItem,
  type UpsertBasisSegmentPayload,
  type UpsertItemMappingPayload,
} from '@/api/basis'
import {
  canEditBasisDraft,
  canPublishBasis,
  filterBasisTree,
  formatBasisEffectiveRange,
} from './basisState'
import BasisMatrix from './BasisMatrix.vue'
import ImportWizard, { type ImportKnowledgeOption } from './ImportWizard.vue'
import MappingDrawer from './MappingDrawer.vue'
import PublishDialog from './PublishDialog.vue'
import SegmentEditor from './SegmentEditor.vue'

const props = withDefaults(
  defineProps<{
    kbId: string
    basisRole: ReportingBasisRole
    userRole?: string | null
    isSystemAdmin?: boolean
    documents?: ImportKnowledgeOption[]
    initialTableId?: string
  }>(),
  {
    userRole: null,
    isSystemAdmin: false,
    documents: () => [],
    initialTableId: '',
  },
)

const emit = defineEmits<{
  'open-document': [payload: BasisSourceAnchor]
}>()

const { t } = useI18n()

const treeNodes = ref<ReportingBasisTreeNode[]>([])
const treeLoading = ref(false)
const treeKeyword = ref('')
const collapsedVersions = reactive<Record<string, boolean>>({})

const selectedTableId = ref('')
const selectedPeriod = ref('')
const selectedVersionNo = ref<number | null>(null)
const activeMatrix = ref<ReportingBasisTableMatrix | null>(null)
const versions = ref<BankBasis[]>([])
const matrixLoading = ref(false)

const creatingDraft = ref(false)
const exporting = ref(false)

const mappingDrawerVisible = ref(false)
const drawerItem = ref<ReportingItem | null>(null)
const drawerSegment = ref<BasisSegment | null>(null)
const drawerMapping = ref<ItemMapping | null>(null)
const savingMapping = ref(false)

const segmentEditorVisible = ref(false)
const editingSegment = ref<BasisSegment | null>(null)
const savingSegment = ref(false)
const deletingSegment = ref(false)

const publishDialogVisible = ref(false)
const publishing = ref(false)

const importWizardVisible = ref(false)

const isBankSpace = computed(() => props.basisRole === 'bank')
const canEdit = computed(() => canEditBasisDraft(props.userRole, props.isSystemAdmin))
const canPublish = computed(() => canPublishBasis(props.userRole, props.isSystemAdmin))
const canImport = computed(() => (isBankSpace.value ? canEdit.value : canPublish.value))
const isDraftEditable = computed(
  () =>
    isBankSpace.value &&
    canEdit.value &&
    activeMatrix.value?.bank_basis?.status === 'draft',
)

const filteredTree = computed(() => filterBasisTree(treeNodes.value, treeKeyword.value))

const selectedCell = computed(() => {
  if (!mappingDrawerVisible.value || !drawerItem.value) return null
  return {
    itemId: drawerItem.value.id,
    segmentId: drawerSegment.value?.id ?? null,
  }
})

const toggleVersionCollapsed = (versionId: string) => {
  collapsedVersions[versionId] = !collapsedVersions[versionId]
}

const formatVersionOption = (ver: BankBasis): string => {
  if (ver.status === 'draft') {
    return t('basis.workspace.versionOptionDraft', { version: ver.version_no })
  }
  const range = formatBasisEffectiveRange(
    ver.effective_from,
    ver.effective_to,
    t('basis.workspace.presentLabel'),
  )
  return range
    ? t('basis.workspace.versionOptionPublishedWithRange', { version: ver.version_no, range })
    : t('basis.workspace.versionOptionPublished', { version: ver.version_no })
}

const loadTree = async () => {
  if (!props.kbId) return
  treeLoading.value = true
  try {
    const res = await getBasisTree(props.kbId)
    treeNodes.value = Array.isArray(res?.data) ? res.data : []

    if (!selectedTableId.value) {
      const targetId =
        props.initialTableId || treeNodes.value[0]?.tables?.[0]?.table?.id || ''
      if (targetId) {
        await selectTable(targetId)
      }
    }
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.loadTreeFailed'))
  } finally {
    treeLoading.value = false
  }
}

const loadActiveTable = async () => {
  if (!props.kbId || !selectedTableId.value) return
  matrixLoading.value = true
  try {
    const params: { period?: string; version?: number } = {}
    if (selectedVersionNo.value) {
      params.version = selectedVersionNo.value
    } else if (selectedPeriod.value.trim()) {
      params.period = selectedPeriod.value.trim()
    }
    const [matRes, verRes] = await Promise.all([
      getBasisTableMatrix(props.kbId, selectedTableId.value, params),
      isBankSpace.value
        ? listBasisTableVersions(props.kbId, selectedTableId.value)
        : Promise.resolve({ success: true, data: [] as BankBasis[] }),
    ])
    activeMatrix.value = matRes?.data ?? null
    versions.value = Array.isArray(verRes?.data) ? verRes.data : []
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.loadMatrixFailed'))
  } finally {
    matrixLoading.value = false
  }
}

const selectTable = async (tableId: string) => {
  selectedTableId.value = tableId
  selectedVersionNo.value = null
  mappingDrawerVisible.value = false
  await loadActiveTable()
}

const handlePeriodChange = async () => {
  selectedVersionNo.value = null
  await loadActiveTable()
}

const handleVersionSelect = async (val: unknown) => {
  const num = typeof val === 'number' ? val : Number(val)
  selectedVersionNo.value = Number.isFinite(num) && num > 0 ? num : null
  await loadActiveTable()
}

const switchToDraftVersion = async () => {
  const draftNo = activeMatrix.value?.bank_basis_status?.draft_version_no
  if (!draftNo) return
  selectedVersionNo.value = draftNo
  await loadActiveTable()
}

const handleCreateDraft = async () => {
  if (!selectedTableId.value || creatingDraft.value) return
  creatingDraft.value = true
  try {
    const res = await createBasisDraft(props.kbId, selectedTableId.value)
    MessagePlugin?.success?.(t('basis.workspace.draftCreatedSuccess'))
    selectedVersionNo.value = res?.data?.version_no ?? null
    await Promise.all([loadTree(), loadActiveTable()])
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.draftCreateFailed'))
  } finally {
    creatingDraft.value = false
  }
}

const handleSelectCell = (payload: {
  item: ReportingItem
  segment: BasisSegment | null
  mapping: ItemMapping | null
}) => {
  drawerItem.value = payload.item
  drawerSegment.value = payload.segment
  drawerMapping.value = payload.mapping
  mappingDrawerVisible.value = true
}

const handleSelectItem = (item: ReportingItem) => {
  drawerItem.value = item
  drawerSegment.value = null
  drawerMapping.value = null
  mappingDrawerVisible.value = true
}

const handleSaveMapping = async (payload: {
  mapping: UpsertItemMappingPayload
  mapId?: string
}) => {
  const bbId = activeMatrix.value?.bank_basis?.id
  if (!bbId || savingMapping.value) return
  savingMapping.value = true
  try {
    const res = await upsertBasisMapping(props.kbId, bbId, payload.mapping, payload.mapId)
    if (res?.data && activeMatrix.value) {
      const saved = res.data
      const list = activeMatrix.value.mappings ?? []
      const idx = list.findIndex(
        (m) =>
          m.id === saved.id ||
          (m.segment_id === saved.segment_id && m.reporting_item_id === saved.reporting_item_id),
      )
      if (idx >= 0) {
        list.splice(idx, 1, saved)
      } else {
        list.push(saved)
      }
      drawerMapping.value = saved
    }
    MessagePlugin?.success?.(t('basis.workspace.mappingSavedSuccess'))
    mappingDrawerVisible.value = false
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.mappingSaveFailed'))
  } finally {
    savingMapping.value = false
  }
}

const openCreateSegment = () => {
  editingSegment.value = null
  segmentEditorVisible.value = true
}

const openEditSegment = (segment: BasisSegment) => {
  editingSegment.value = segment
  segmentEditorVisible.value = true
}

const handleSaveSegment = async (payload: {
  segment: UpsertBasisSegmentPayload
  segmentId?: string
}) => {
  const bbId = activeMatrix.value?.bank_basis?.id
  if (!bbId || savingSegment.value) return
  savingSegment.value = true
  try {
    await upsertBasisSegment(props.kbId, bbId, payload.segment, payload.segmentId)
    MessagePlugin?.success?.(t('basis.workspace.segmentSavedSuccess'))
    segmentEditorVisible.value = false
    await loadActiveTable()
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.segmentSaveFailed'))
  } finally {
    savingSegment.value = false
  }
}

const handleDeleteSegment = async (segmentId: string) => {
  const bbId = activeMatrix.value?.bank_basis?.id
  if (!bbId || deletingSegment.value) return
  deletingSegment.value = true
  try {
    await deleteBasisSegment(props.kbId, bbId, segmentId)
    MessagePlugin?.success?.(t('basis.workspace.segmentDeletedSuccess'))
    segmentEditorVisible.value = false
    await loadActiveTable()
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.segmentDeleteFailed'))
  } finally {
    deletingSegment.value = false
  }
}

const handlePublishDraft = async (payload: { effective_from: string; change_note: string }) => {
  const bbId = activeMatrix.value?.bank_basis?.id
  if (!bbId || publishing.value) return
  publishing.value = true
  try {
    const res = await publishBasisDraft(props.kbId, bbId, payload)
    MessagePlugin?.success?.(t('basis.workspace.publishSuccess'))
    publishDialogVisible.value = false
    selectedVersionNo.value = res?.data?.version_no ?? null
    await Promise.all([loadTree(), loadActiveTable()])
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.publishFailed'))
  } finally {
    publishing.value = false
  }
}

const handleExportWide = async () => {
  if (!selectedTableId.value || exporting.value) return
  exporting.value = true
  try {
    const blob = await exportBasisTableWide(props.kbId, selectedTableId.value, {
      period: selectedPeriod.value.trim() || undefined,
      style: 'east_wide',
    })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    const baseName = activeMatrix.value?.table?.name || selectedTableId.value
    link.href = url
    link.download = `${baseName}.xlsx`
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.workspace.exportFailed'))
  } finally {
    exporting.value = false
  }
}

const handleJumpAnchor = (anchor: BasisSourceAnchor) => {
  emit('open-document', anchor)
}

const handleImportApplied = async () => {
  await loadTree()
  if (selectedTableId.value) {
    await loadActiveTable()
  }
}

watch(
  () => props.kbId,
  () => {
    selectedTableId.value = ''
    activeMatrix.value = null
    versions.value = []
    loadTree()
  },
  { immediate: true },
)

watch(
  () => props.initialTableId,
  (nextId) => {
    if (nextId && nextId !== selectedTableId.value) {
      selectTable(nextId)
    }
  },
)
</script>

<style scoped lang="less">
.basis-workspace {
  display: flex;
  height: 100%;
  min-height: 0;
  background: var(--td-bg-color-container);
  border-top: 1px solid var(--td-component-stroke);
}

.basis-sidebar {
  width: 280px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  border-right: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-secondarycontainer);
  min-height: 0;
}

.basis-sidebar__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 12px 8px;
  gap: 8px;
}

.basis-sidebar__title {
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.basis-sidebar__actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

.basis-sidebar__search {
  padding: 0 12px 10px;
}

.basis-sidebar__state,
.basis-sidebar__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 36px 16px;
  text-align: center;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);

  p {
    margin: 0;
  }
}

.basis-tree {
  flex: 1 1 auto;
  overflow-y: auto;
  padding: 0 8px 12px;
}

.tree-version-group {
  margin-bottom: 6px;
}

.tree-version-header {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  font-weight: 600;
  cursor: pointer;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }
}

.tree-version-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tree-version-count {
  margin-left: auto;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-variant-numeric: tabular-nums;
}

.tree-table-list {
  list-style: none;
  margin: 2px 0 0;
  padding: 0 0 0 10px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.tree-table-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 7px 10px;
  border-radius: var(--app-radius-sm);
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.is-active {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
  }
}

.tree-table-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-width: 0;
}

.tree-table-name {
  font-size: var(--app-text-xs);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tree-table-code {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  flex-shrink: 0;
}

.tree-table-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.status-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  background: var(--td-bg-color-component);
  color: var(--td-text-color-secondary);

  &.is-published {
    background: var(--td-success-color-1);
    color: var(--td-success-color-7);
  }
  &.is-draft {
    background: var(--td-brand-color-1);
    color: var(--td-brand-color-7);
  }
  &.is-warn {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }
}

.basis-main {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: 12px 16px;
  gap: 10px;
}

.basis-main__placeholder {
  flex: 1 1 auto;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
}

.basis-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.basis-toolbar__title-block {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.table-title {
  margin: 0;
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.meta-code {
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-xs);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}

.basis-toolbar__controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.toolbar-control {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.toolbar-label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  white-space: nowrap;
}

.period-input {
  width: 136px;
}

.version-select {
  width: 210px;
}

.draft-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 12px;
  border: 1px solid var(--td-brand-color-3);
  border-radius: var(--app-radius-sm);
  background: var(--td-brand-color-1);
  color: var(--td-brand-color-7);
  font-size: var(--app-text-xs);

  &__info {
    display: flex;
    align-items: center;
    gap: 6px;
    font-weight: 500;
  }
}

.basis-main__body {
  flex: 1 1 auto;
  min-height: 0;
}
</style>
