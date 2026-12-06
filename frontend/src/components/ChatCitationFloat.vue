<template>
  <Teleport to="body">
    <div v-if="float.visible" class="chat-citation-float" :class="`chat-citation-float--${float.type}`"
      :style="{ top: `${float.top}px`, left: `${float.left}px` }"
      @mouseenter="onEnter?.()" @mouseleave="onLeave?.()">
      <template v-if="float.type === 'web'">
        <div class="chat-citation-float__header">
          <span class="chat-citation-float__icon chat-citation-float__icon--web" aria-hidden="true" />
          <div class="chat-citation-float__title">{{ float.title || float.url }}</div>
        </div>
        <a v-if="float.url" class="chat-citation-float__link" :href="float.url" target="_blank"
          rel="noopener noreferrer">{{ float.url }}</a>
      </template>
      <template v-else>
        <div class="chat-citation-float__header">
          <span class="chat-citation-float__icon chat-citation-float__icon--book" aria-hidden="true" />
          <div class="chat-citation-float__title">{{ float.title }}</div>
        </div>
        <div v-if="float.loading" class="chat-citation-float__muted">{{ loadingText }}</div>
        <div v-else-if="float.error" class="chat-citation-float__error">{{ float.error }}</div>
        <div v-else class="chat-citation-float__body">{{ plainContent }}</div>
        <div v-if="canCorrectCitation" class="chat-citation-float__footer">
          <button
            type="button"
            class="chat-citation-float__correct-btn"
            @click.stop="openCorrectionModal"
          >
            <t-icon name="error-circle" size="13px" />
            <span>{{ t('chat.citationCorrection.actionShort') }}</span>
          </button>
        </div>
      </template>
    </div>
  </Teleport>
  <CitationCorrectionModal
    v-if="correctionModalVisible"
    v-model:visible="correctionModalVisible"
    :target="correctionTarget"
  />
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CitationFloatState } from '@/composables/useChatCitationPopover'
import CitationCorrectionModal from '@/components/CitationCorrectionModal.vue'
import type { CitationCorrectionTarget } from '@/components/citationCorrectionState'

const props = withDefaults(defineProps<{
  float: CitationFloatState
  onEnter?: () => void
  onLeave?: () => void
  allowCorrection?: boolean
}>(), {
  allowCorrection: true,
})

const { t } = useI18n()
const loadingText = computed(() => t('common.loading'))

const correctionModalVisible = ref(false)
const correctionTarget = ref<CitationCorrectionTarget | null>(null)

const canCorrectCitation = computed(() =>
  props.allowCorrection !== false &&
  props.float.type === 'kb' &&
  !props.float.loading &&
  Boolean(props.float.knowledgeId && (props.float.clauseKey || props.float.chunkId)),
)

function openCorrectionModal() {
  if (!props.float.knowledgeId) return
  correctionTarget.value = {
    sessionId: props.float.sessionId,
    messageId: props.float.messageId,
    query: props.float.query,
    wrongKnowledgeId: props.float.knowledgeId,
    wrongDocumentTitle: props.float.documentTitle || props.float.title,
    wrongClauseKey: props.float.clauseKey,
    wrongClauseLabel: props.float.clauseLabel,
    chunkId: props.float.chunkId,
    knowledgeBaseId: props.float.knowledgeBaseId,
  }
  props.onLeave?.()
  correctionModalVisible.value = true
}

// 预览只放纯文本摘录，去掉 Markdown 标记和多余空行
const plainContent = computed(() => props.float.content
  .replace(/^\s*([-*_])\1{2,}\s*$/gm, '')
  .replace(/^#{1,6}\s+/gm, '')
  .replace(/^\s*>\s?/gm, '')
  .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
  .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
  .replace(/(\*\*|__|`)/g, '')
  .replace(/\n{2,}/g, '\n')
  .trim())
</script>

<style lang="less">
@import './css/chat-citations.less';
</style>
