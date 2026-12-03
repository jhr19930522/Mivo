<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useI18n } from 'vue-i18n';
import { listKnowledgeBases } from '@/api/knowledge-base';
import { groupSpacesByTier, type SpaceTierItem } from '@/views/knowledge/spaceGrouping';
import { useAuthStore } from '@/stores/auth';
import { useUIStore } from '@/stores/ui';
import type { SpaceType } from '@/utils/kbPermission';

const props = defineProps<{
  collapsed?: boolean;
}>();

const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const authStore = useAuthStore();
const uiStore = useUIStore();

const spaces = ref<Array<SpaceTierItem & { name?: string; my_role?: string }>>([]);
const loading = ref(false);
const collapsedTiers = reactive<Record<SpaceType, boolean>>({
  public_plaza: false,
  department_project: false,
  personal_vault: false,
});

const activeSpaceId = computed(() => {
  const param = route.params.kbId;
  return typeof param === 'string' ? param : '';
});

const tierGroups = computed(() => groupSpacesByTier(spaces.value));

const loadSpaces = async () => {
  if (!authStore.isLoggedIn) {
    spaces.value = [];
    return;
  }
  loading.value = true;
  try {
    const res: any = await listKnowledgeBases();
    spaces.value = Array.isArray(res?.data) ? res.data : [];
  } catch {
    spaces.value = [];
  } finally {
    loading.value = false;
  }
};

const toggleTier = (tier: SpaceType) => {
  collapsedTiers[tier] = !collapsedTiers[tier];
};

const openSpace = (spaceId: string) => {
  router.push(`/platform/knowledge-bases/${spaceId}`);
};

const openCreateSpace = () => {
  uiStore.openCreateKB();
};

watch(
  () => [authStore.effectiveTenantId, authStore.user?.id],
  () => {
    void loadSpaces();
  },
);

watch(
  () => uiStore.showKBEditorModal,
  (visible, prevVisible) => {
    if (prevVisible && !visible) {
      void loadSpaces();
    }
  },
);

onMounted(() => {
  void loadSpaces();
});
</script>

<template>
  <div v-if="!props.collapsed && tierGroups.length > 0" class="space-sidebar-groups" data-testid="space-sidebar-groups">
    <div v-for="group in tierGroups" :key="group.spaceType" class="space-tier-group">
      <div
        class="space-tier-header"
        role="button"
        tabindex="0"
        :aria-expanded="!collapsedTiers[group.spaceType]"
        @click="toggleTier(group.spaceType)"
        @keydown.enter.prevent="toggleTier(group.spaceType)"
      >
        <t-icon :name="group.icon" size="13px" class="space-tier-icon" />
        <span class="space-tier-title">{{ t(group.labelKey) }}</span>
        <span class="space-tier-count">{{ group.items.length }}</span>
        <t-icon
          :name="collapsedTiers[group.spaceType] ? 'chevron-right' : 'chevron-down'"
          size="12px"
          class="space-tier-chevron"
        />
      </div>

      <div v-show="!collapsedTiers[group.spaceType]" class="space-tier-list">
        <button
          v-for="space in group.items"
          :key="space.id"
          type="button"
          class="space-tier-item"
          :class="{ 'is-active': activeSpaceId === space.id }"
          :title="space.name || space.id"
          @click="openSpace(space.id)"
        >
          <span class="space-tier-item-name">{{ space.name || space.id }}</span>
        </button>
      </div>
    </div>

    <button
      v-if="authStore.hasRole('contributor')"
      type="button"
      class="space-sidebar-create-btn"
      @click="openCreateSpace"
    >
      <t-icon name="add" size="14px" />
      <span>{{ t('space.createAction') }}</span>
    </button>
  </div>
</template>

<style scoped lang="less">
.space-sidebar-groups {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 6px 8px 10px;
}

.space-tier-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.space-tier-header {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 8px;
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  border-radius: var(--app-radius-sm);
  user-select: none;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }
}

.space-tier-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.space-tier-count {
  font-size: var(--app-text-xs);
  opacity: 0.7;
}

.space-tier-list {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding-left: 6px;
}

.space-tier-item {
  display: flex;
  align-items: center;
  width: 100%;
  padding: 6px 10px;
  border: none;
  background: transparent;
  border-radius: var(--app-radius-sm);
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  text-align: left;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.is-active {
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.space-tier-item-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.space-sidebar-create-btn {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
  padding: 6px 10px;
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  cursor: pointer;

  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
}
</style>
