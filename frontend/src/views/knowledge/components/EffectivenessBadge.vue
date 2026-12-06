<template>
  <span
    v-if="spec"
    class="effectiveness-badge"
    :class="[`effectiveness-badge--${spec.tone}`, { 'is-compact': compact }]"
    :data-effectiveness-status="spec.status"
    :title="t(spec.labelKey)"
  >
    <span class="effectiveness-badge__dot" aria-hidden="true" />
    <span class="effectiveness-badge__label">{{ t(spec.labelKey) }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { EffectivenessStatus } from '../../../api/regulation'
import { getEffectivenessBadgeSpec } from '../regulationDisplay'

const props = withDefaults(
  defineProps<{
    status?: EffectivenessStatus | string | null
    compact?: boolean
  }>(),
  {
    status: null,
    compact: false,
  },
)

const { t } = useI18n()

const spec = computed(() => getEffectivenessBadgeSpec(props.status))
</script>

<style scoped lang="less">
.effectiveness-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  padding: 2px 8px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-pill);
  font-size: var(--app-text-xs);
  font-weight: 500;
  line-height: 16px;
  white-space: nowrap;
  flex-shrink: 0;

  &.is-compact {
    padding: 1px 6px;
    gap: 4px;
    font-size: var(--app-text-2xs);
    line-height: 15px;
  }
}

.effectiveness-badge__dot {
  width: 6px;
  height: 6px;
  border-radius: var(--app-radius-pill);
  flex-shrink: 0;
}

.effectiveness-badge__label {
  overflow: hidden;
  text-overflow: ellipsis;
}

.effectiveness-badge--effective {
  background: var(--td-success-color-1);
  border-color: var(--td-success-color-3);
  color: var(--td-success-color-7);

  .effectiveness-badge__dot {
    background: var(--td-success-color);
  }
}

.effectiveness-badge--partially_amended {
  background: var(--td-warning-color-1);
  border-color: var(--td-warning-color-3);
  color: var(--td-warning-color-7);

  .effectiveness-badge__dot {
    background: var(--td-warning-color);
  }
}

.effectiveness-badge--repealed {
  background: var(--td-error-color-1);
  border-color: var(--td-error-color-3);
  color: var(--td-error-color-7);
  opacity: 0.88;

  .effectiveness-badge__dot {
    background: var(--td-error-color);
  }
}

.effectiveness-badge--not_yet_effective {
  background: color-mix(in srgb, #2563eb 10%, var(--td-bg-color-secondarycontainer));
  border-color: color-mix(in srgb, #2563eb 30%, var(--td-component-border));
  color: color-mix(in srgb, #2563eb 78%, var(--td-text-color-secondary));

  .effectiveness-badge__dot {
    background: color-mix(in srgb, #2563eb 78%, var(--td-gray-color-7));
  }
}
</style>
