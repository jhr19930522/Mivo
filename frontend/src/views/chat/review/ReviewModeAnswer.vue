<template>
  <div class="review-mode-answer">
    <template v-if="parsed.isReviewStructured">
      <div
        v-if="parsed.preamble"
        class="review-mode-answer__preamble markdown-content"
        v-stable-html="renderMarkdown(parsed.preamble)"
      />

      <section
        v-for="section in parsed.sections"
        :key="section.id"
        class="review-section-card"
        :class="`review-section-card--${section.kind}`"
        :data-review-section="section.kind"
      >
        <header class="review-section-card__header">
          <span class="review-section-card__icon" aria-hidden="true">
            <t-icon :name="sectionIcon(section.kind)" size="15px" />
          </span>
          <h3 class="review-section-card__title">{{ section.title }}</h3>
          <span
            v-if="section.kind === 'conclusion' && !streaming && section.uncitedCount > 0"
            class="review-section-card__status is-warning"
          >
            <t-icon name="error-circle" size="13px" />
            <span>{{ t('chat.review.uncitedSummary', { count: section.uncitedCount }) }}</span>
          </span>
          <span
            v-else-if="section.kind === 'conclusion' && !streaming && section.items.length > 0 && section.uncitedCount === 0"
            class="review-section-card__status is-verified"
          >
            <t-icon name="check-circle" size="13px" />
            <span>{{ t('chat.review.allCited') }}</span>
          </span>
        </header>

        <div v-if="section.kind === 'conclusion'" class="review-section-card__body review-section-card__body--conclusion">
          <div
            v-if="!streaming && section.uncitedCount > 0"
            class="review-uncited-banner"
            role="status"
          >
            <t-icon name="error-circle-filled" size="15px" class="review-uncited-banner__icon" />
            <span>{{ t('chat.review.uncitedBanner', { count: section.uncitedCount }) }}</span>
          </div>

          <div
            v-for="item in section.items"
            :key="item.id"
            class="review-conclusion-item"
            :class="{ 'is-uncited': !streaming && item.uncited }"
            :data-uncited="!streaming && item.uncited ? 'true' : 'false'"
          >
            <span
              v-if="!streaming && item.uncited"
              class="review-conclusion-item__badge"
              :title="t('chat.review.uncitedBanner', { count: section.uncitedCount })"
            >
              <t-icon name="error-circle" size="12px" />
              <span>{{ t('chat.review.uncitedBadge') }}</span>
            </span>
            <div
              class="review-conclusion-item__content markdown-content"
              v-stable-html="renderMarkdown(item.markdown)"
            />
          </div>
        </div>

        <dl v-else-if="section.filingRules" class="filing-rules">
          <div v-for="(rule, index) in section.filingRules" :key="index" class="filing-rule">
            <dt>{{ rule.label }}</dt>
            <dd class="markdown-content" v-stable-html="renderMarkdown(rule.markdown)" />
          </div>
        </dl>

        <div
          v-else
          class="review-section-card__body markdown-content"
          v-stable-html="renderMarkdown(section.body)"
        />
      </section>
    </template>

    <div
      v-else
      class="ai-markdown-template markdown-content"
      v-stable-html="renderMarkdown(content)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { vStableHtml } from '@/directives/stableHtml'
import { parseReviewAnswer, type ReviewSectionKind } from './reviewSections'

const props = withDefaults(
  defineProps<{
    content: string
    renderMarkdown: (markdown: string) => string
    streaming?: boolean
  }>(),
  {
    streaming: false,
  },
)

const { t } = useI18n()

const parsed = computed(() => parseReviewAnswer(props.content))

function sectionIcon(kind: ReviewSectionKind): string {
  switch (kind) {
    case 'intent':
      return 'compass'
    case 'regulations':
      return 'book-open'
    case 'conflicts':
      return 'swap'
    case 'rules':
      return 'check-double'
    case 'conclusion':
      return 'fact-check'
    default:
      return 'file-copy'
  }
}
</script>

<style scoped lang="less">
@import '../../../components/css/chat-markdown.less';
@import '../../../components/css/chat-citations.less';

.review-mode-answer {
  display: flex;
  flex-direction: column;
  container-type: inline-size;
  gap: 24px;
  overflow-wrap: anywhere;
  width: 100%;
  min-width: 0;
}

.review-mode-answer__preamble {
  margin-bottom: 2px;
}

.markdown-content {
  .chat-markdown-typography();
  .chat-citation-pills();
}

.review-section-card {
  min-width: 0;

  &--conclusion {
    padding: 16px 20px;
    border-radius: var(--app-radius-lg);
    background: color-mix(in srgb, var(--td-brand-color) 7%, var(--td-bg-color-container));

    .review-section-card__title,
    .review-section-card__icon {
      color: var(--td-brand-color-8);
    }

    .review-conclusion-item:first-of-type .review-conclusion-item__content {
      font-weight: 600;
      font-size: var(--app-text-2xl);
    }
  }

  &--regulations {
    border-top: 1px solid var(--td-component-stroke);
    padding-top: 16px;

    .review-section-card__body {
      font-size: var(--app-text-base);
      color: var(--td-text-color-secondary);
    }
  }
}

.filing-rules {
  display: grid;
  gap: 16px;
  margin: 0;
}

.filing-rule {
  display: grid;
  grid-template-columns: 4em minmax(0, 1fr);
  gap: 16px;
  font-size: var(--app-text-lg);
  line-height: 1.75;

  dt {
    font-weight: 600;
    color: var(--td-text-color-primary);
  }

  dd {
    margin: 0;
    font-size: inherit;
  }
}

@container (max-width: 440px) {
  .filing-rule {
    grid-template-columns: minmax(0, 1fr);
    gap: 4px;
  }

  .review-section-card--conclusion {
    padding: 12px;
  }
}

.review-section-card__header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
}

.review-section-card__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.review-section-card--conflicts .review-section-card__icon {
  color: var(--td-warning-color);
}

.review-section-card__title {
  flex: 1 1 max-content;
  min-width: 0;
  margin: 0;
  font-size: var(--app-text-xl);
  font-weight: 600;
  line-height: 20px;
  color: var(--td-text-color-primary);
}

.review-section-card__status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 500;
  max-width: 100%;

  &.is-warning {
    background: color-mix(in srgb, var(--td-warning-color) 16%, transparent);
    color: var(--td-warning-color-7);
  }

  &.is-verified {
    color: var(--td-brand-color-8);
  }
}

.review-section-card__body {
  min-width: 0;

  &--conclusion {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
}

.review-uncited-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border-radius: var(--app-radius-md);
  border: 1px solid color-mix(in srgb, var(--td-warning-color) 42%, transparent);
  background: color-mix(in srgb, var(--td-warning-color) 12%, var(--td-bg-color-container));
  color: var(--td-warning-color-7);
  font-size: var(--app-text-sm);
  line-height: 1.5;

  &__icon {
    flex-shrink: 0;
    color: var(--td-warning-color);
  }
}

.review-conclusion-item {
  position: relative;
  min-width: 0;

  &.is-uncited {
    padding: 8px 10px;
    border-radius: var(--app-radius-md);
    background: color-mix(in srgb, var(--td-warning-color) 14%, var(--td-bg-color-container));
  }
}

.review-conclusion-item__badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 4px;
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: color-mix(in srgb, var(--td-warning-color) 22%, transparent);
  color: var(--td-warning-color-7);
  font-size: var(--app-text-xs);
  font-weight: 600;
  line-height: 1.4;
}

.review-conclusion-item__content {
  min-width: 0;

  :deep(> p:first-child),
  :deep(> ul:first-child),
  :deep(> ol:first-child) {
    margin-top: 0;
  }

  :deep(> p:last-child),
  :deep(> ul:last-child),
  :deep(> ol:last-child) {
    margin-bottom: 0;
  }
}
</style>
