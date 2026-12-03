<template>
  <aside class="workbench-left-pane" :class="{ 'is-collapsed': collapsed }">
    <div v-if="collapsed" class="workbench-left-pane__rail">
      <t-tooltip :content="t('knowledgeBase.workbench.expandLeftPane')" placement="right">
        <button
          type="button"
          class="workbench-left-pane__icon-btn"
          :aria-label="t('knowledgeBase.workbench.expandLeftPane')"
          @click="emit('update:collapsed', false)"
        >
          <t-icon name="chevron-right-double" size="16px" />
        </button>
      </t-tooltip>
    </div>

    <div v-else class="workbench-left-pane__inner">
      <!-- Section 1: Space Switcher (Public Plaza / Department & Project / Personal Vault) -->
      <section class="workbench-pane-section workbench-pane-section--spaces">
        <header class="workbench-pane-section__header">
          <span class="workbench-pane-section__title">{{ t('knowledgeBase.workbench.spacesHeading') }}</span>
          <div class="workbench-pane-section__actions">
            <t-tooltip v-if="canCreateSpace" :content="t('knowledgeBase.workbench.createSpace')" placement="top">
              <button
                type="button"
                class="workbench-left-pane__icon-btn workbench-create-space-btn"
                :aria-label="t('knowledgeBase.workbench.createSpace')"
                @click="emit('create-space')"
              >
                <t-icon name="add" size="15px" />
              </button>
            </t-tooltip>
            <t-tooltip :content="t('knowledgeBase.workbench.collapseLeftPane')" placement="top">
              <button
                type="button"
                class="workbench-left-pane__icon-btn"
                :aria-label="t('knowledgeBase.workbench.collapseLeftPane')"
                @click="emit('update:collapsed', true)"
              >
                <t-icon name="chevron-left-double" size="15px" />
              </button>
            </t-tooltip>
          </div>
        </header>

        <div class="workbench-space-list">
          <div v-if="!spaceGroups.length" class="workbench-pane-empty">
            {{ t('knowledgeBase.workbench.emptySpaces') }}
          </div>
          <div v-for="group in spaceGroups" :key="group.key" class="workbench-space-group">
            <div class="workbench-space-group__label">
              <t-icon :name="spaceTierIcon(group.key)" size="12px" />
              <span>{{ spaceTierLabel(group.key) }}</span>
            </div>
            <button
              v-for="space in group.spaces"
              :key="space.id"
              type="button"
              class="workbench-space-item"
              :class="{ active: space.id === currentSpaceId }"
              :data-space-id="space.id"
              :data-space-type="group.key"
              :title="space.name"
              @click="emit('select-space', space.id)"
            >
              <t-icon :name="space.type === 'faq' ? 'chat-bubble-help' : 'folder'" size="14px" class="workbench-space-item__icon" />
              <span class="workbench-space-item__name">{{ space.name }}</span>
              <span v-if="space.knowledge_count !== undefined" class="workbench-space-item__count">
                {{ space.knowledge_count }}
              </span>
            </button>
          </div>
        </div>
      </section>

      <!-- Section 2: Folder Tree for the active Space -->
      <section v-if="currentSpaceId" class="workbench-pane-section workbench-pane-section--folders">
        <header class="workbench-pane-section__header">
          <span class="workbench-pane-section__title">{{ t('knowledgeBase.folderTree.title') }}</span>
          <span v-if="folderTree && !folderTreeLoading" class="workbench-pane-section__meta">
            {{ folderTree.total_document_count }}
          </span>
        </header>
        <div class="workbench-folder-container">
          <KbFolderTree
            embedded
            :tree="folderTree"
            :selected-path="selectedFolderPath"
            :loading="folderTreeLoading"
            :can-edit="canEdit"
            :can-delete="canDeleteFolder"
            :root-label="rootLabel"
            @select="emit('select-folder', $event)"
            @rename="emit('rename-folder', $event)"
            @delete="emit('delete-folder', $event)"
          />
        </div>
      </section>

      <!-- Section 3: Tag Filter for the active Space -->
      <section v-if="currentSpaceId" class="workbench-pane-section workbench-pane-section--tags">
        <header class="workbench-pane-section__header">
          <span class="workbench-pane-section__title">
            {{ t('knowledgeBase.workbench.tagsHeading') }}
            <span v-if="selectedTagIds.length" class="workbench-pane-section__badge">{{ selectedTagIds.length }}</span>
          </span>
          <button
            v-if="selectedTagIds.length"
            type="button"
            class="workbench-clear-btn"
            @click="emit('update:selectedTagIds', [])"
          >
            {{ t('knowledgeBase.workbench.clearTagFilter') }}
          </button>
        </header>

        <t-input
          :value="tagSearchQuery"
          size="small"
          clearable
          class="workbench-tag-search"
          :placeholder="t('knowledgeBase.tagSearchPlaceholder')"
          @update:value="(val: string) => emit('update:tagSearchQuery', val)"
        >
          <template #prefix-icon>
            <t-icon name="search" size="13px" />
          </template>
        </t-input>

        <div class="workbench-tag-list">
          <t-loading v-if="tagLoading && !tags.length" size="small" />
          <button
            v-for="tag in tags"
            :key="tag.id"
            type="button"
            class="workbench-tag-item"
            :class="{ active: selectedTagIds.includes(tag.id) }"
            :data-tag-id="tag.id"
            :title="tag.name"
            @click="toggleTag(tag.id)"
          >
            <span
              v-if="tag.color"
              class="workbench-tag-item__dot"
              :style="{ backgroundColor: tag.color }"
              aria-hidden="true"
            />
            <t-icon v-else name="discount" size="12px" class="workbench-tag-item__icon" />
            <span class="workbench-tag-item__name">{{ tag.name }}</span>
          </button>
          <div v-if="!tagLoading && !tags.length" class="workbench-pane-empty">
            {{ t(tagSearchQuery ? 'knowledgeBase.tagEmptyResult' : 'knowledgeBase.noTags') }}
          </div>
          <t-button
            v-if="tagHasMore"
            variant="text"
            size="small"
            :loading="tagLoadingMore"
            @click="emit('load-more-tags')"
          >
            {{ t('tenant.loadMore') }}
          </t-button>
        </div>
      </section>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { KnowledgeFolderTree } from '@/api/knowledge-base/index'
import KbFolderTree from './KbFolderTree.vue'
import { groupSpacesByTier, type SpaceType, type WorkbenchSpaceItem } from '../workbenchSpaces'

interface WorkbenchTag {
  id: string
  name: string
  color?: string
}

const props = withDefaults(defineProps<{
  spaces: WorkbenchSpaceItem[]
  currentSpaceId: string
  currentUserId?: string
  canCreateSpace?: boolean
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
  folderTreeLoading?: boolean
  canEdit?: boolean
  canDeleteFolder?: boolean
  rootLabel?: string
  tags: WorkbenchTag[]
  selectedTagIds: string[]
  tagSearchQuery: string
  tagLoading?: boolean
  tagHasMore?: boolean
  tagLoadingMore?: boolean
  collapsed?: boolean
}>(), {
  currentUserId: '',
  canCreateSpace: false,
  folderTreeLoading: false,
  canEdit: false,
  canDeleteFolder: false,
  rootLabel: '',
  tagLoading: false,
  tagHasMore: false,
  tagLoadingMore: false,
  collapsed: false,
})

const emit = defineEmits<{
  'select-space': [spaceId: string]
  'create-space': []
  'select-folder': [path: string]
  'rename-folder': [payload: { from: string; to: string }]
  'delete-folder': [payload: { path: string; name: string; totalCount: number }]
  'update:selectedTagIds': [tagIds: string[]]
  'update:tagSearchQuery': [query: string]
  'load-more-tags': []
  'update:collapsed': [collapsed: boolean]
}>()

const { t } = useI18n()

const spaceGroups = computed(() => groupSpacesByTier(props.spaces, props.currentUserId))

function spaceTierLabel(tier: SpaceType): string {
  switch (tier) {
    case 'public_plaza':
      return t('knowledgeBase.workbench.spaceTypePublicPlaza')
    case 'personal_vault':
      return t('knowledgeBase.workbench.spaceTypePersonalVault')
    case 'department_project':
    default:
      return t('knowledgeBase.workbench.spaceTypeDepartmentProject')
  }
}

function spaceTierIcon(tier: SpaceType): string {
  switch (tier) {
    case 'public_plaza':
      return 'earth'
    case 'personal_vault':
      return 'lock-on'
    case 'department_project':
    default:
      return 'usergroup'
  }
}

function toggleTag(tagId: string) {
  const exists = props.selectedTagIds.includes(tagId)
  const next = exists
    ? props.selectedTagIds.filter((id) => id !== tagId)
    : [...props.selectedTagIds, tagId]
  emit('update:selectedTagIds', next)
}
</script>

<style scoped lang="less">
.workbench-left-pane {
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  width: 256px;
  min-height: 0;
  padding-right: 12px;
  margin-right: 16px;
  border-right: 1px solid var(--td-component-stroke);
  box-sizing: border-box;

  &.is-collapsed {
    width: auto;
    padding-right: 8px;
    margin-right: 8px;
  }
}

.workbench-left-pane__rail {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding-top: 2px;
}

.workbench-left-pane__inner {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  gap: 14px;
  padding-bottom: 12px;
  scrollbar-width: thin;
}

.workbench-pane-section {
  display: flex;
  flex-direction: column;
  min-height: 0;
  gap: 6px;

  & + & {
    padding-top: 12px;
    border-top: 1px solid var(--td-component-stroke);
  }
}

.workbench-pane-section__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-height: 24px;
}

.workbench-pane-section__title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-sm);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.workbench-pane-section__meta {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-variant-numeric: tabular-nums;
}

.workbench-pane-section__badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: var(--app-radius-pill);
  background: var(--app-selection-bg);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-variant-numeric: tabular-nums;
}

.workbench-pane-section__actions {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.workbench-left-pane__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-brand-color);
  }
}

.workbench-space-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 240px;
  overflow-y: auto;
  scrollbar-width: thin;
}

.workbench-space-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.workbench-space-group__label {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 2px 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.workbench-space-item {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  height: 30px;
  padding: 0 8px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-primary);
  font-family: var(--app-font-family);
  font-size: var(--app-text-md);
  text-align: left;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.active {
    background: var(--app-selection-bg);
    color: var(--td-brand-color);
    font-weight: 500;

    .workbench-space-item__icon {
      color: var(--td-brand-color);
    }
  }
}

.workbench-space-item__icon {
  flex-shrink: 0;
  color: var(--td-text-color-secondary);
}

.workbench-space-item__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.workbench-space-item__count {
  flex-shrink: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-variant-numeric: tabular-nums;
}

.workbench-folder-container {
  max-height: 260px;
  overflow-y: auto;
  scrollbar-width: thin;
}

.workbench-clear-btn {
  border: 0;
  padding: 0;
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;

  &:hover {
    color: var(--td-brand-color);
  }
}

.workbench-tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 180px;
  overflow-y: auto;
  padding-top: 2px;
  scrollbar-width: thin;
}

.workbench-tag-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  height: 24px;
  padding: 0 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-pill);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-family: var(--app-font-family);
  font-size: var(--app-text-xs);
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, border-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-text-color-primary);
  }

  &.active {
    background: var(--app-selection-bg);
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.workbench-tag-item__icon {
  flex-shrink: 0;
}

.workbench-tag-item__dot {
  flex-shrink: 0;
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.workbench-tag-item__name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.workbench-pane-empty {
  padding: 4px 6px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}
</style>
