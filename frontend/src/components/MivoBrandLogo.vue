<template>
  <span
    class="mivo-brand-logo"
    :class="[`mivo-brand-logo--${size}`, `mivo-brand-logo--${variant}`]"
    aria-label="Mivo"
  >
    <svg
      class="mivo-brand-logo__mark"
      viewBox="0 0 64 64"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
    >
      <defs>
        <linearGradient :id="gradientId" x1="6" y1="6" x2="58" y2="58" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stop-color="#10B981" />
          <stop offset="100%" stop-color="#059669" />
        </linearGradient>
      </defs>
      <rect
        x="4"
        y="4"
        width="56"
        height="56"
        rx="15"
        :fill="variant === 'inverted' ? 'rgba(255, 255, 255, 0.96)' : `url(#${gradientId})`"
      />
      <path
        d="M17.5 45V20.5C17.5 19.3954 18.3954 18.5 19.5 18.5H21.9C22.64 18.5 23.32 18.91 23.67 19.57L32 35.1L40.33 19.57C40.68 18.91 41.36 18.5 42.1 18.5H44.5C45.6046 18.5 46.5 19.3954 46.5 20.5V45"
        :stroke="variant === 'inverted' ? '#059669' : '#FFFFFF'"
        stroke-width="5.2"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
      <circle cx="32" cy="14.5" r="2.6" :fill="variant === 'inverted' ? '#10B981' : '#A7F3D0'" />
    </svg>
    <span class="mivo-brand-logo__wordmark">Mivo</span>
  </span>
</template>

<script setup lang="ts">
import { useId } from 'vue'

withDefaults(defineProps<{
  size?: 'md' | 'lg'
  variant?: 'default' | 'inverted'
}>(), {
  size: 'md',
  variant: 'default',
})

const gradientId = `mivo-brand-grad-${useId()}`
</script>

<style scoped lang="less">
.mivo-brand-logo {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: var(--td-text-color-primary);
  user-select: none;
  line-height: 1;
}

.mivo-brand-logo--inverted {
  color: #ffffff;
}

.mivo-brand-logo__mark {
  display: block;
  flex-shrink: 0;
}

.mivo-brand-logo__wordmark {
  font-family: -apple-system, BlinkMacSystemFont, 'Inter', 'Segoe UI', Roboto, sans-serif;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: currentColor;
}

.mivo-brand-logo--md {
  .mivo-brand-logo__mark {
    width: 24px;
    height: 24px;
  }

  .mivo-brand-logo__wordmark {
    font-size: var(--app-text-3xl);
  }
}

.mivo-brand-logo--lg {
  gap: 10px;

  .mivo-brand-logo__mark {
    width: 30px;
    height: 30px;
  }

  .mivo-brand-logo__wordmark {
    font-size: var(--app-text-4xl);
  }
}
</style>
