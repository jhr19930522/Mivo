<template>
  <t-dialog
    :visible="visible"
    :header="$t('basis.publish.title')"
    :footer="false"
    width="460px"
    :close-on-overlay-click="!publishing"
    destroy-on-close
    @close="handleClose"
  >
    <div class="publish-dialog" data-testid="publish-dialog">
      <p class="publish-dialog__subtitle">
        {{
          $t('basis.publish.subtitle', {
            table: tableName || '-',
            version: draftVersionNo ?? 1,
          })
        }}
      </p>

      <div class="form-grid">
        <label class="form-field">
          <span class="form-label is-required">{{ $t('basis.publish.effectiveFromLabel') }}</span>
          <t-input
            v-model="effectiveFrom"
            size="small"
            :placeholder="$t('basis.publish.effectiveFromPlaceholder')"
            data-testid="publish-effective-from"
          />
          <span
            v-if="validationErrors.includes('effective_from_required')"
            class="form-error"
          >
            {{ $t('basis.publish.errorEffectiveFromRequired') }}
          </span>
          <span
            v-else-if="validationErrors.includes('effective_from_invalid')"
            class="form-error"
          >
            {{ $t('basis.publish.errorEffectiveFromInvalid') }}
          </span>
        </label>

        <label class="form-field">
          <span class="form-label is-required">{{ $t('basis.publish.changeNoteLabel') }}</span>
          <t-textarea
            v-model="changeNote"
            :autosize="{ minRows: 3, maxRows: 6 }"
            :placeholder="$t('basis.publish.changeNotePlaceholder')"
            data-testid="publish-change-note"
          />
          <span
            v-if="validationErrors.includes('change_note_required')"
            class="form-error"
          >
            {{ $t('basis.publish.errorChangeNoteRequired') }}
          </span>
        </label>
      </div>

      <footer class="dialog-footer">
        <t-button variant="outline" size="small" :disabled="publishing" @click="handleClose">
          {{ $t('basis.common.cancel') }}
        </t-button>
        <t-button
          theme="primary"
          size="small"
          :loading="publishing"
          data-testid="publish-confirm-btn"
          @click="handleSubmit"
        >
          {{ $t('basis.publish.confirmAction') }}
        </t-button>
      </footer>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { validatePublishInput, type PublishValidationErrorCode } from './basisState'

const props = withDefaults(
  defineProps<{
    visible: boolean
    tableName?: string
    draftVersionNo?: number
    publishing?: boolean
  }>(),
  {
    visible: false,
    tableName: '',
    draftVersionNo: 1,
    publishing: false,
  },
)

const emit = defineEmits<{
  'update:visible': [visible: boolean]
  confirm: [payload: { effective_from: string; change_note: string }]
}>()

const effectiveFrom = ref('')
const changeNote = ref('')
const validationErrors = ref<PublishValidationErrorCode[]>([])

const todayIsoDate = (): string => {
  const now = new Date()
  const y = now.getFullYear()
  const m = String(now.getMonth() + 1).padStart(2, '0')
  const d = String(now.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

watch(
  () => props.visible,
  (open) => {
    if (open) {
      effectiveFrom.value = todayIsoDate()
      changeNote.value = ''
      validationErrors.value = []
    }
  },
  { immediate: true },
)

const handleClose = () => {
  if (props.publishing) return
  emit('update:visible', false)
}

const handleSubmit = () => {
  if (props.publishing) return
  const result = validatePublishInput(effectiveFrom.value, changeNote.value)
  validationErrors.value = result.errors
  if (!result.valid) return
  emit('confirm', {
    effective_from: result.effectiveFrom,
    change_note: result.changeNote,
  })
}
</script>

<style scoped lang="less">
.publish-dialog {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.publish-dialog__subtitle {
  margin: 0;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.form-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.form-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);

  &.is-required::after {
    content: ' *';
    color: var(--td-error-color);
  }
}

.form-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
}
</style>
