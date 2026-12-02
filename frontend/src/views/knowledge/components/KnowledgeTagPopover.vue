<template>
  <div class="knowledge-tag-anchor" @click.stop @mousedown.stop>
    <t-popup :visible="visible" :disabled="disabled" trigger="click" placement="bottom-left" attach="body"
      destroy-on-close overlay-class-name="knowledge-tag-popover" :overlay-inner-style="{ padding: '8px' }"
      @visible-change="changeVisible">
      <span class="knowledge-tag-trigger">
        <slot />
      </span>
      <template #content>
        <section v-if="visible" class="tag-popover-panel" :aria-label="$t('knowledgeBase.tagEditDialogHeading')">
          <KnowledgeTagPicker :kb-id="kbId" :selected-ids="selectedIds" @update:selected-ids="selectedIds = $event"
            @busy-change="busy = $event" @changed="emit('changed', $event)" @tags-loaded="mergeKnownTags" />
          <footer class="tag-popover-footer">
            <span>{{ $t('knowledgeBase.tagSelectedCount', { count: selectedIds.length }) }}</span>
            <t-button size="small" variant="text" theme="default" :disabled="busy || saving" @click="changeVisible(false)">{{ $t('common.cancel') }}</t-button>
            <t-button size="small" theme="primary" :disabled="busy" :loading="saving" @click="save">{{ $t('common.confirm') }}</t-button>
          </footer>
        </section>
      </template>
    </t-popup>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import { updateKnowledgeTagBatch } from '@/api/knowledge-base';
import KnowledgeTagPicker from './KnowledgeTagPicker.vue';
type TagSummary = { id: string; name?: string; color?: string; source?: 'manual' | 'ai' };
const props = defineProps<{
  kbId: string;
  knowledgeId: string;
  tags: TagSummary[];
  visible: boolean;
  disabled?: boolean;
  saveTags?: (knowledgeId: string, tagIds: string[], tags: Array<{ id: string; name: string; color?: string; source?: 'manual' | 'ai' }>) => Promise<void> | void;
}>();
const emit = defineEmits<{
  'update:visible': [visible: boolean];
  changed: [payload?: { deletedTagId?: string }];
}>();
const { t } = useI18n();
const selectedIds = ref<string[]>([]);
const knownTagNames = ref<Record<string, { name: string; color?: string; source?: 'manual' | 'ai' }>>({});
const busy = ref(false);
const saving = ref(false);
const mergeKnownTags = (items: Array<{ id: string; name?: string; color?: string; source?: 'manual' | 'ai' }>) => {
  const next = { ...knownTagNames.value };
  for (const tag of items) {
    if (tag?.id && tag.name) {
      next[tag.id] = {
        name: tag.name,
        color: tag.color,
        source: tag.source ?? next[tag.id]?.source,
      };
    }
  }
  knownTagNames.value = next;
};
watch(() => props.visible, open => {
  if (open) {
    mergeKnownTags(props.tags);
    selectedIds.value = props.tags.map(tag => tag.id);
  }
}, { immediate: true });
function changeVisible(visible: boolean) {
  if (busy.value || saving.value || (visible && props.disabled)) return;
  emit('update:visible', visible);
}
async function save() {
  if (busy.value || saving.value) return;
  if (props.saveTags) {
    const nextIds = [...selectedIds.value];
    const resolvedTags = nextIds.map((id) => {
      const existing = props.tags.find((tag) => tag.id === id);
      const known = knownTagNames.value[id];
      const source = existing?.source ?? known?.source;
      return {
        id,
        name: existing?.name || known?.name || id,
        color: existing?.color || known?.color,
        ...(source ? { source } : {}),
      };
    });
    emit('update:visible', false);
    await props.saveTags(props.knowledgeId, nextIds, resolvedTags);
    return;
  }
  saving.value = true;
  try {
    await updateKnowledgeTagBatch({ updates: { [props.knowledgeId]: [...selectedIds.value] } });
    MessagePlugin.success(t('knowledgeBase.tagUpdateSuccess'));
    emit('update:visible', false);
    emit('changed');
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'));
  } finally { saving.value = false; }
}
</script>

<style scoped lang="less">
.knowledge-tag-anchor {
  display: inline-flex;
  min-width: 0;
  max-width: 100%;
  width: auto;
}
.knowledge-tag-trigger {
  display: inline-flex;
  min-width: 0;
  max-width: 100%;
}
.knowledge-tag-anchor :deep(.t-popup__reference) {
  display: inline-flex;
  width: auto;
  max-width: 100%;
}
.tag-popover-panel { width: min(232px, calc(100vw - 48px)); }
.tag-popover-panel :deep(.knowledge-tag-picker) { margin-top: 0; gap: 6px; }
.tag-popover-panel :deep(.tag-picker-list) { max-height: min(160px, 28vh); }
.tag-popover-panel :deep(.tag-picker-list:has(.tag-picker-empty)) { max-height: none; }
.tag-popover-panel :deep(.tag-picker-empty) { padding: 6px 2px; }
.tag-popover-footer {
  display: flex; align-items: center; gap: 4px; margin-top: 8px; padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
  > span { flex: 1; font-size: var(--app-text-sm); color: var(--td-text-color-placeholder); }
}
</style>
