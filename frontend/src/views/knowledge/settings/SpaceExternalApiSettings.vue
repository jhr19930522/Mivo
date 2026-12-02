<template>
  <div class="form-item space-external-api" data-testid="space-external-api-settings">
    <div class="space-external-api__header">
      <div class="space-external-api__info">
        <label class="form-label" for="space-external-api-switch">
          {{ t('space.externalApi.title') }}
        </label>
        <p class="form-tip">
          {{ t('space.externalApi.description') }}
        </p>
      </div>
      <t-tooltip
        v-if="disabledTooltip"
        :content="disabledTooltip"
        placement="top"
      >
        <span>
          <t-switch
            id="space-external-api-switch"
            :value="effectiveEnabled"
            :disabled="isDisabled"
            @change="handleToggle"
          />
        </span>
      </t-tooltip>
      <t-switch
        v-else
        id="space-external-api-switch"
        :value="effectiveEnabled"
        :disabled="isDisabled"
        @change="handleToggle"
      />
    </div>

    <p v-if="isPersonalVault" class="space-external-api__notice space-external-api__notice--vault">
      <t-icon name="lock-on" size="14px" />
      <span>{{ t('space.externalApi.personalVaultDisabledDesc') }}</span>
    </p>
    <p v-else-if="!canManage" class="space-external-api__notice">
      <t-icon name="info-circle" size="14px" />
      <span>{{ t('space.externalApi.adminOnlyHint') }}</span>
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    spaceType?: string
    canManage: boolean
  }>(),
  {
    modelValue: false,
    spaceType: 'department_project',
    canManage: false,
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const { t } = useI18n()

const isPersonalVault = computed(() => props.spaceType === 'personal_vault')
const isDisabled = computed(() => isPersonalVault.value || !props.canManage)
const effectiveEnabled = computed(() => (isPersonalVault.value ? false : Boolean(props.modelValue)))

const disabledTooltip = computed(() => {
  if (isPersonalVault.value) return t('space.externalApi.personalVaultDisabledDesc')
  if (!props.canManage) return t('space.externalApi.adminOnlyHint')
  return ''
})

watch(
  [isPersonalVault, () => props.modelValue],
  ([vault, current]) => {
    if (vault && current) {
      emit('update:modelValue', false)
    }
  },
  { immediate: true },
)

const handleToggle = (value: string | number | boolean) => {
  if (isDisabled.value) return
  emit('update:modelValue', Boolean(value))
}
</script>

<style scoped lang="less">
.space-external-api {
  padding: 12px 14px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm, 6px);
  background: var(--td-bg-color-secondarycontainer);
}

.space-external-api__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.space-external-api__info {
  flex: 1;
  min-width: 0;

  .form-label {
    margin-bottom: 4px;
  }

  .form-tip {
    margin: 0;
  }
}

.space-external-api__notice {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 10px 0 0;
  font-size: 12px;
  color: var(--td-text-color-secondary);

  &--vault {
    color: var(--td-warning-color-7, var(--td-text-color-secondary));
  }
}
</style>
