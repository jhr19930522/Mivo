<template>
  <div class="review-filter-bar" :class="{ 'is-expanded': expanded, 'is-disabled': disabled }">
    <div class="review-filter-bar__header">
      <button
        type="button"
        class="review-filter-bar__toggle"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        <t-icon name="filter" size="14px" class="review-filter-bar__icon" />
        <span class="review-filter-bar__title">{{ t('chat.review.filterBarTitle') }}</span>
        <span v-if="activeCount === 0" class="review-filter-bar__summary">
          {{ t('chat.review.defaultEffectiveOnly') }}
        </span>
        <span v-else class="review-filter-bar__count">
          {{ t('chat.review.activeFilterCount', { count: activeCount }) }}
        </span>
        <span v-if="draft.includeRepealed" class="review-filter-bar__chip is-warn">
          {{ t('chat.review.includeRepealed') }}
        </span>
        <span v-if="draft.includeNotYetEffective" class="review-filter-bar__chip is-info">
          {{ t('chat.review.includeNotYetEffective') }}
        </span>
        <t-icon
          :name="expanded ? 'chevron-up' : 'chevron-down'"
          size="14px"
          class="review-filter-bar__chevron"
        />
      </button>

      <button
        v-if="activeCount > 0"
        type="button"
        class="review-filter-bar__reset"
        :disabled="disabled"
        @click="resetFilters"
      >
        {{ t('chat.review.resetFilters') }}
      </button>
    </div>

    <div v-if="expanded" class="review-filter-bar__panel">
      <div class="review-filter-bar__switches">
        <label class="review-filter-bar__switch-item">
          <input
            :checked="draft.includeRepealed"
            type="checkbox"
            class="review-filter-bar__checkbox"
            :disabled="disabled"
            data-filter-field="include_repealed"
            @change="onToggleRepealed"
          />
          <span>{{ t('chat.review.includeRepealed') }}</span>
        </label>

        <label class="review-filter-bar__switch-item">
          <input
            :checked="draft.includeNotYetEffective"
            type="checkbox"
            class="review-filter-bar__checkbox"
            :disabled="disabled"
            data-filter-field="include_not_yet_effective"
            @change="onToggleNotYetEffective"
          />
          <span>{{ t('chat.review.includeNotYetEffective') }}</span>
        </label>
      </div>

      <div class="review-filter-bar__fields">
        <label class="review-filter-bar__field">
          <span class="review-filter-bar__label">{{ t('chat.review.docNumbersLabel') }}</span>
          <input
            :value="draft.docNumbersText"
            type="text"
            class="review-filter-bar__input"
            :disabled="disabled"
            :placeholder="t('chat.review.docNumbersPlaceholder')"
            data-filter-field="doc_numbers"
            @input="onDocNumbersInput"
          />
        </label>

        <div class="review-filter-bar__field review-filter-bar__field--dates">
          <span class="review-filter-bar__label">{{ t('chat.review.effectiveDateRange') }}</span>
          <div class="review-filter-bar__date-range">
            <input
              :value="draft.effectiveFrom"
              type="date"
              class="review-filter-bar__input review-filter-bar__input--date"
              :disabled="disabled"
              :aria-label="t('chat.review.effectiveFromPlaceholder')"
              data-filter-field="effective_from"
              @change="onEffectiveFromChange"
            />
            <span class="review-filter-bar__date-sep">–</span>
            <input
              :value="draft.effectiveTo"
              type="date"
              class="review-filter-bar__input review-filter-bar__input--date"
              :disabled="disabled"
              :aria-label="t('chat.review.effectiveToPlaceholder')"
              data-filter-field="effective_to"
              @change="onEffectiveToChange"
            />
          </div>
        </div>

        <label class="review-filter-bar__field">
          <span class="review-filter-bar__label">{{ t('chat.review.businessLinesLabel') }}</span>
          <input
            :value="draft.businessLinesText"
            type="text"
            class="review-filter-bar__input"
            :disabled="disabled"
            :placeholder="t('chat.review.businessLinesPlaceholder')"
            data-filter-field="business_lines"
            @input="onBusinessLinesInput"
          />
        </label>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RegulationFilter } from '@/api/regulation'
import {
  buildRegulationFilter,
  countActiveRegulationFilters,
  createDefaultRegulationFilter,
  createRegulationFilterDraft,
} from './reviewFilter'

const props = withDefaults(
  defineProps<{
    modelValue?: RegulationFilter
    disabled?: boolean
    defaultExpanded?: boolean
  }>(),
  {
    modelValue: undefined,
    disabled: false,
    defaultExpanded: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: RegulationFilter]
  change: [value: RegulationFilter]
}>()

const { t } = useI18n()
const expanded = ref(props.defaultExpanded)
const draft = reactive(createRegulationFilterDraft(props.modelValue))

watch(
  () => props.modelValue,
  (next) => {
    if (!next) return
    const current = buildRegulationFilter(draft)
    if (JSON.stringify(current) === JSON.stringify(next)) return
    Object.assign(draft, createRegulationFilterDraft(next))
  },
  { deep: true },
)

const normalizedFilter = computed<RegulationFilter>(() => buildRegulationFilter(draft))
const activeCount = computed(() => countActiveRegulationFilters(normalizedFilter.value))

function emitFilter() {
  const payload = buildRegulationFilter(draft)
  emit('update:modelValue', payload)
  emit('change', payload)
}

function onToggleRepealed(event: Event) {
  draft.includeRepealed = Boolean((event.target as HTMLInputElement | null)?.checked)
  emitFilter()
}

function onToggleNotYetEffective(event: Event) {
  draft.includeNotYetEffective = Boolean((event.target as HTMLInputElement | null)?.checked)
  emitFilter()
}

function onDocNumbersInput(event: Event) {
  draft.docNumbersText = String((event.target as HTMLInputElement | null)?.value ?? '')
  emitFilter()
}

function onEffectiveFromChange(event: Event) {
  draft.effectiveFrom = String((event.target as HTMLInputElement | null)?.value ?? '')
  emitFilter()
}

function onEffectiveToChange(event: Event) {
  draft.effectiveTo = String((event.target as HTMLInputElement | null)?.value ?? '')
  emitFilter()
}

function onBusinessLinesInput(event: Event) {
  draft.businessLinesText = String((event.target as HTMLInputElement | null)?.value ?? '')
  emitFilter()
}

function resetFilters() {
  Object.assign(draft, createRegulationFilterDraft(createDefaultRegulationFilter()))
  emitFilter()
}
</script>

<style scoped lang="less">
.review-filter-bar {
  width: 100%;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-lg);
  background: var(--td-bg-color-secondarycontainer);
  box-sizing: border-box;
  margin-bottom: 8px;
  transition: border-color var(--app-motion-fast) ease;

  &.is-expanded {
    border-color: color-mix(in srgb, var(--td-brand-color) 32%, var(--td-component-stroke));
  }

  &.is-disabled {
    opacity: 0.7;
  }
}

.review-filter-bar__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 5px 10px;
}

.review-filter-bar__toggle {
  flex: 1;
  min-width: 0;
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  text-align: left;
  cursor: pointer;

  &:hover {
    color: var(--td-text-color-primary);
  }
}

.review-filter-bar__icon {
  color: var(--td-brand-color);
  flex-shrink: 0;
}

.review-filter-bar__title {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.review-filter-bar__summary {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-xs);
}

.review-filter-bar__count {
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  background: color-mix(in srgb, var(--td-brand-color) 14%, transparent);
  color: var(--td-brand-color);
  font-size: var(--app-text-xs);
  font-weight: 500;
}

.review-filter-bar__chip {
  padding: 1px 6px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 500;

  &.is-warn {
    background: color-mix(in srgb, var(--td-warning-color) 18%, transparent);
    color: var(--td-warning-color-7);
  }

  &.is-info {
    background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
    color: var(--td-brand-color);
  }
}

.review-filter-bar__chevron {
  margin-left: auto;
  color: var(--td-text-color-placeholder);
  flex-shrink: 0;
}

.review-filter-bar__reset {
  flex-shrink: 0;
  padding: 2px 8px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs);
  cursor: pointer;

  &:hover:not(:disabled) {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }

  &:disabled {
    cursor: not-allowed;
    opacity: 0.5;
  }
}

.review-filter-bar__panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 8px 10px 10px;
  border-top: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
  border-bottom-left-radius: inherit;
  border-bottom-right-radius: inherit;
}

.review-filter-bar__switches {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 16px;
}

.review-filter-bar__switch-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  cursor: pointer;
  user-select: none;
}

.review-filter-bar__checkbox {
  width: 14px;
  height: 14px;
  accent-color: var(--td-brand-color);
  cursor: pointer;
}

.review-filter-bar__fields {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;

  @media (max-width: 820px) {
    grid-template-columns: 1fr;
  }
}

.review-filter-bar__field {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.review-filter-bar__label {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  font-weight: 500;
}

.review-filter-bar__input {
  width: 100%;
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  box-sizing: border-box;
  outline: none;

  &:focus {
    border-color: var(--td-brand-color);
  }

  &:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }
}

.review-filter-bar__date-range {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.review-filter-bar__input--date {
  min-width: 0;
  flex: 1;
  padding: 0 6px;
}

.review-filter-bar__date-sep {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-xs);
  flex-shrink: 0;
}
</style>
