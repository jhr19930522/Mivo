<template>
  <!-- Docked in-place slide-over reading column (Mivo three-column workbench) -->
  <transition v-if="docked" name="doc-docked-slide">
    <aside
      v-if="visible"
      class="doc-docked-drawer"
      :class="{ 'doc-docked-drawer--resizing': resizing }"
      :style="{ width: `${width}px` }"
      role="complementary"
      :aria-label="ariaLabel"
    >
      <div
        class="doc-docked-resize-handle"
        role="separator"
        aria-orientation="vertical"
        :aria-label="resizeLabel"
        @mousedown.prevent="emit('resize-start', $event)"
      >
        <div class="doc-docked-resize-line" />
      </div>
      <div class="doc-docked-drawer__header">
        <div class="doc-docked-drawer__header-slot">
          <slot name="header" />
        </div>
        <button
          type="button"
          class="doc-docked-drawer__close"
          :title="closeLabel"
          :aria-label="closeLabel"
          @click="emit('close')"
        >
          <t-icon name="close" size="16px" />
        </button>
      </div>
      <div class="doc-docked-drawer__scroll">
        <slot />
      </div>
    </aside>
  </transition>

  <!-- Legacy teleported overlay drawer (non-workbench mode or external hosts) -->
  <template v-else>
    <teleport to="body">
      <div
        v-if="visible"
        class="doc-drawer-resize-handle"
        :style="{ right: `${width}px` }"
        role="separator"
        aria-orientation="vertical"
        @mousedown.prevent="emit('resize-start', $event)"
      >
        <div class="doc-drawer-resize-line" />
      </div>
    </teleport>
    <t-drawer
      :visible="visible"
      :zIndex="2000"
      :size="`${width}px`"
      attach="body"
      :closeBtn="true"
      :footer="false"
      :class="['doc-main-drawer', { 'doc-main-drawer--resizing': resizing }]"
      @close="emit('close')"
    >
      <template #header>
        <slot name="header" />
      </template>
      <slot />
    </t-drawer>
  </template>
</template>

<script setup lang="ts">
defineProps<{
  docked: boolean
  visible: boolean
  width: number
  resizing: boolean
  ariaLabel?: string
  resizeLabel?: string
  closeLabel?: string
}>()

const emit = defineEmits<{
  close: []
  'resize-start': [event: MouseEvent]
}>()
</script>

<style scoped lang="less">
.doc-docked-drawer {
  position: relative;
  display: flex;
  flex-direction: column;
  flex: 0 0 auto;
  min-width: 360px;
  max-width: 65%;
  height: 100%;
  min-height: 0;
  margin-left: 16px;
  border-left: 1px solid var(--td-component-stroke);
  background: var(--td-bg-color-container);
  box-sizing: border-box;
  overflow: hidden;

  &--resizing {
    transition: none;
  }
}

.doc-docked-resize-handle {
  position: absolute;
  top: 0;
  left: -4px;
  width: 8px;
  height: 100%;
  cursor: col-resize;
  z-index: 4;
  display: flex;
  align-items: center;
  justify-content: center;

  &:hover .doc-docked-resize-line {
    background: var(--td-brand-color);
  }
}

.doc-docked-resize-line {
  width: 2px;
  height: 100%;
  background: transparent;
  transition: background-color var(--app-motion-fast) ease;
}

.doc-docked-drawer__header {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  padding: 12px 14px 12px 18px;
  border-bottom: 1px solid var(--td-component-stroke);
  min-width: 0;
}

.doc-docked-drawer__header-slot {
  flex: 1 1 auto;
  min-width: 0;

  :deep(.doc-drawer-header) {
    padding-right: 0;
  }
}

.doc-docked-drawer__close {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }
}

.doc-docked-drawer__scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 16px 18px 24px;
  scrollbar-width: thin;
}

.doc-docked-slide-enter-active,
.doc-docked-slide-leave-active {
  transition: opacity var(--app-motion-base) ease, transform var(--app-motion-base) ease;
}

.doc-docked-slide-enter-from,
.doc-docked-slide-leave-to {
  opacity: 0;
  transform: translateX(16px);
}
</style>
