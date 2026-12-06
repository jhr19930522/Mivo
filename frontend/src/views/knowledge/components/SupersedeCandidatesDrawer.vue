<template>
  <t-drawer
    :visible="visible"
    size="520px"
    placement="right"
    :header="t('knowledgeBase.regulation.supersedeDrawerTitle')"
    :footer="false"
    :close-on-overlay-click="true"
    @close="closeDrawer"
  >
    <div class="supersede-drawer-body" data-testid="supersede-candidates-drawer">
      <p class="supersede-drawer-desc">
        {{ t('knowledgeBase.regulation.supersedeDrawerDescription') }}
      </p>

      <div v-if="!canResolve" class="supersede-readonly-notice" data-testid="supersede-readonly-notice">
        <t-icon name="info-circle" size="14px" />
        <span>{{ t('knowledgeBase.regulation.supersedeReadOnlyHint') }}</span>
      </div>

      <div v-if="loading && !candidates.length" class="supersede-drawer-state">
        <t-loading size="small" />
        <span>{{ t('knowledgeBase.regulation.supersedeLoading') }}</span>
      </div>

      <div v-else-if="!candidates.length" class="supersede-drawer-empty" data-testid="supersede-empty">
        <t-icon name="check-circle" size="20px" />
        <span>{{ t('knowledgeBase.regulation.supersedeEmpty') }}</span>
      </div>

      <div v-else class="supersede-candidate-list">
        <article
          v-for="candidate in candidates"
          :key="candidate.id"
          class="supersede-card"
          :class="{ 'is-duplicate': isDuplicate(candidate) }"
          :data-candidate-id="candidate.id"
          :data-candidate-kind="candidate.kind"
        >
          <header class="supersede-card__header">
            <span
              class="supersede-kind-badge"
              :class="isDuplicate(candidate) ? 'is-duplicate' : 'is-new-version'"
            >
              {{
                isDuplicate(candidate)
                  ? t('knowledgeBase.regulation.supersedeKindDuplicate')
                  : t('knowledgeBase.regulation.supersedeKindNewVersion')
              }}
            </span>
            <span v-if="formatDate(candidate.created_at)" class="supersede-card__time">
              {{ formatDate(candidate.created_at) }}
            </span>
          </header>

          <p v-if="isDuplicate(candidate)" class="supersede-card__duplicate-note">
            {{ t('knowledgeBase.regulation.supersedeDuplicateHint') }}
          </p>

          <div class="supersede-card__pair">
            <div class="supersede-doc-row">
              <span class="supersede-doc-label">
                {{ t('knowledgeBase.regulation.supersedeNewDocLabel') }}
              </span>
              <button
                type="button"
                class="supersede-doc-link"
                :data-open-doc="candidate.new_knowledge_id"
                @click="emit('open-document', candidate.new_knowledge_id)"
              >
                {{ candidate.new_title || candidate.new_knowledge_id }}
              </button>
            </div>

            <div class="supersede-doc-row">
              <span class="supersede-doc-label">
                {{ t('knowledgeBase.regulation.supersedeOldDocLabel') }}
              </span>
              <button
                type="button"
                class="supersede-doc-link"
                :data-open-doc="candidate.old_knowledge_id"
                @click="emit('open-document', candidate.old_knowledge_id)"
              >
                {{ candidate.old_title || candidate.old_knowledge_id }}
              </button>
            </div>
          </div>

          <div
            v-if="hasMetrics(candidate)"
            class="supersede-card__metrics"
          >
            <span
              v-if="formatSimilarity(candidate.title_similarity)"
              class="supersede-metric-pill"
              data-metric="title_similarity"
            >
              {{
                t('knowledgeBase.regulation.supersedeTitleSimilarity', {
                  percent: formatSimilarity(candidate.title_similarity),
                })
              }}
            </span>
            <span
              v-if="formatSimilarity(candidate.clause_overlap)"
              class="supersede-metric-pill"
              data-metric="clause_overlap"
            >
              {{
                t('knowledgeBase.regulation.supersedeClauseOverlap', {
                  percent: formatSimilarity(candidate.clause_overlap),
                })
              }}
            </span>
          </div>

          <footer v-if="canResolve" class="supersede-card__actions">
            <template v-if="!isDuplicate(candidate)">
              <button
                type="button"
                class="supersede-action-btn supersede-action-btn--danger"
                :disabled="Boolean(resolvingById[candidate.id])"
                data-resolve-action="mark_repealed"
                @click="handleResolve(candidate, 'mark_repealed')"
              >
                {{ t('knowledgeBase.regulation.supersedeActionMarkRepealed') }}
              </button>
              <button
                type="button"
                class="supersede-action-btn supersede-action-btn--warning"
                :disabled="Boolean(resolvingById[candidate.id])"
                data-resolve-action="mark_partial"
                @click="handleResolve(candidate, 'mark_partial')"
              >
                {{ t('knowledgeBase.regulation.supersedeActionMarkPartial') }}
              </button>
            </template>
            <button
              type="button"
              class="supersede-action-btn"
              :disabled="Boolean(resolvingById[candidate.id])"
              data-resolve-action="dismiss"
              @click="handleResolve(candidate, 'dismiss')"
            >
              {{ t('knowledgeBase.regulation.supersedeActionDismiss') }}
            </button>
          </footer>
        </article>
      </div>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  resolveSupersedeCandidate,
  type SupersedeCandidate,
  type SupersedeResolveAction,
} from '@/api/regulation'
import {
  formatSimilarityPercent,
  isDuplicateCandidate,
} from '../regulationDisplay'

withDefaults(
  defineProps<{
    visible: boolean
    candidates: SupersedeCandidate[]
    loading?: boolean
    canResolve?: boolean
  }>(),
  {
    visible: false,
    candidates: () => [],
    loading: false,
    canResolve: false,
  },
)

const emit = defineEmits<{
  'update:visible': [visible: boolean]
  resolved: [payload: { candidate: SupersedeCandidate; action: SupersedeResolveAction }]
  'open-document': [knowledgeId: string]
}>()

const { t } = useI18n()
const resolvingById = reactive<Record<string, boolean>>({})

const isDuplicate = (candidate: SupersedeCandidate) => isDuplicateCandidate(candidate)
const formatSimilarity = (score?: number) => formatSimilarityPercent(score)
const hasMetrics = (candidate: SupersedeCandidate) =>
  Boolean(formatSimilarity(candidate.title_similarity) || formatSimilarity(candidate.clause_overlap))

const formatDate = (iso?: string): string => {
  if (!iso) return ''
  const match = iso.match(/^(\d{4}-\d{2}-\d{2})/)
  return match ? match[1] : ''
}

const closeDrawer = () => {
  emit('update:visible', false)
}

const handleResolve = async (
  candidate: SupersedeCandidate,
  action: SupersedeResolveAction,
) => {
  if (!candidate?.id || resolvingById[candidate.id]) return
  resolvingById[candidate.id] = true
  try {
    await resolveSupersedeCandidate(candidate.id, action)
    MessagePlugin?.success?.(t('knowledgeBase.regulation.supersedeResolveSuccess'))
    emit('resolved', { candidate, action })
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('knowledgeBase.regulation.supersedeResolveFailed'))
  } finally {
    delete resolvingById[candidate.id]
  }
}
</script>

<style scoped lang="less">
.supersede-drawer-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.supersede-drawer-desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.supersede-readonly-notice {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
}

.supersede-drawer-state,
.supersede-drawer-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 28px 16px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.supersede-candidate-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.supersede-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);

  &.is-duplicate {
    background: var(--td-bg-color-secondarycontainer);
  }
}

.supersede-card__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.supersede-kind-badge {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 500;

  &.is-new-version {
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);
  }

  &.is-duplicate {
    background: var(--td-bg-color-component);
    color: var(--td-text-color-secondary);
  }
}

.supersede-card__time {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
  font-variant-numeric: tabular-nums;
}

.supersede-card__duplicate-note {
  margin: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.supersede-card__pair {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.supersede-doc-row {
  display: flex;
  align-items: baseline;
  gap: 8px;
  font-size: var(--app-text-sm);
  min-width: 0;
}

.supersede-doc-label {
  flex: 0 0 64px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  white-space: nowrap;
}

.supersede-doc-link {
  min-width: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: color var(--app-motion-fast) ease;

  &:hover {
    color: var(--td-brand-color);
    text-decoration: underline;
  }
}

.supersede-card__metrics {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.supersede-metric-pill {
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  font-variant-numeric: tabular-nums;
}

.supersede-card__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding-top: 6px;
  border-top: 1px solid var(--td-component-stroke);
}

.supersede-action-btn {
  height: 28px;
  padding: 0 10px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  font-weight: 500;
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover:not(:disabled) {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }

  &:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  &--danger {
    border-color: var(--td-error-color-3);
    background: var(--td-error-color-1);
    color: var(--td-error-color-7);

    &:hover:not(:disabled) {
      border-color: var(--td-error-color);
      background: var(--td-error-color-2);
      color: var(--td-error-color-8);
    }
  }

  &--warning {
    border-color: var(--td-warning-color-3);
    background: var(--td-warning-color-1);
    color: var(--td-warning-color-7);

    &:hover:not(:disabled) {
      border-color: var(--td-warning-color);
      background: var(--td-warning-color-2);
      color: var(--td-warning-color-8);
    }
  }
}
</style>
