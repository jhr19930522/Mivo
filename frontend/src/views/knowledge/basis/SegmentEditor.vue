<template>
  <t-drawer
    :visible="visible"
    size="520px"
    placement="right"
    :header="segment ? $t('basis.segment.editTitle') : $t('basis.segment.createTitle')"
    :footer="false"
    :close-on-overlay-click="!saving && !deleting"
    @close="closeDrawer"
  >
    <div class="segment-editor" data-testid="segment-editor">
      <div class="form-grid">
        <label class="form-field">
          <span class="form-label is-required">{{ $t('basis.segment.nameLabel') }}</span>
          <t-input
            v-model="form.name"
            size="small"
            :placeholder="$t('basis.segment.namePlaceholder')"
            data-testid="segment-name-input"
          />
          <span v-if="nameError" class="form-error">{{ $t('basis.segment.nameRequired') }}</span>
        </label>

        <div class="form-row-two">
          <label class="form-field">
            <span class="form-label">{{ $t('basis.segment.sourceSystemsLabel') }}</span>
            <t-input v-model="form.source_systems" size="small" />
          </label>
          <label class="form-field">
            <span class="form-label">{{ $t('basis.segment.sourceScreensLabel') }}</span>
            <t-input v-model="form.source_screens" size="small" />
          </label>
        </div>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.collectionScopeLabel') }}</span>
          <t-textarea v-model="form.collection_scope" :autosize="{ minRows: 2, maxRows: 5 }" />
        </label>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.filtersLabel') }}</span>
          <t-textarea v-model="form.filters" :autosize="{ minRows: 2, maxRows: 5 }" />
        </label>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.businessRulesLabel') }}</span>
          <t-textarea v-model="form.business_rules" :autosize="{ minRows: 2, maxRows: 5 }" />
        </label>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.remarksLabel') }}</span>
          <t-textarea v-model="form.remarks" :autosize="{ minRows: 2, maxRows: 4 }" />
        </label>

        <div class="section-divider">{{ $t('basis.segment.technicalSectionTitle') }}</div>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.techMainTableLabel') }}</span>
          <t-input v-model="form.tech_main_table" size="small" />
        </label>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.techJoinsLabel') }}</span>
          <t-textarea v-model="form.tech_joins" :autosize="{ minRows: 2, maxRows: 5 }" />
        </label>

        <label class="form-field">
          <span class="form-label">{{ $t('basis.segment.techConditionsLabel') }}</span>
          <t-textarea v-model="form.tech_conditions" :autosize="{ minRows: 2, maxRows: 5 }" />
        </label>
      </div>

      <footer class="editor-footer">
        <div class="editor-footer__left">
          <template v-if="segment">
            <t-button
              v-if="!confirmingDelete"
              variant="text"
              theme="danger"
              size="small"
              :disabled="saving || deleting"
              data-testid="segment-delete-btn"
              @click="confirmingDelete = true"
            >
              {{ $t('basis.segment.deleteAction') }}
            </t-button>
            <div v-else class="delete-confirm-inline">
              <span class="delete-confirm-text">{{ $t('basis.segment.deleteConfirmHint') }}</span>
              <t-button
                theme="danger"
                size="small"
                :loading="deleting"
                data-testid="segment-delete-confirm-btn"
                @click="emit('delete', segment.id)"
              >
                {{ $t('basis.common.confirm') }}
              </t-button>
              <t-button
                variant="outline"
                size="small"
                :disabled="deleting"
                @click="confirmingDelete = false"
              >
                {{ $t('basis.common.cancel') }}
              </t-button>
            </div>
          </template>
        </div>

        <div class="editor-footer__right">
          <t-button variant="outline" size="small" :disabled="saving || deleting" @click="closeDrawer">
            {{ $t('basis.common.cancel') }}
          </t-button>
          <t-button
            theme="primary"
            size="small"
            :loading="saving"
            :disabled="deleting"
            data-testid="segment-save-btn"
            @click="handleSave"
          >
            {{ $t('basis.common.save') }}
          </t-button>
        </div>
      </footer>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import type { BasisSegment, UpsertBasisSegmentPayload } from '../../../api/basis'

const props = withDefaults(
  defineProps<{
    visible: boolean
    segment: BasisSegment | null
    nextSeq?: number
    saving?: boolean
    deleting?: boolean
  }>(),
  {
    visible: false,
    segment: null,
    nextSeq: 1,
    saving: false,
    deleting: false,
  },
)

const emit = defineEmits<{
  'update:visible': [visible: boolean]
  save: [payload: { segment: UpsertBasisSegmentPayload; segmentId?: string }]
  delete: [segmentId: string]
}>()

const nameError = ref(false)
const confirmingDelete = ref(false)

const form = reactive({
  name: '',
  seq: 1,
  source_systems: '',
  source_screens: '',
  collection_scope: '',
  filters: '',
  business_rules: '',
  remarks: '',
  tech_main_table: '',
  tech_joins: '',
  tech_conditions: '',
})

watch(
  () => [props.visible, props.segment?.id, props.nextSeq],
  () => {
    if (!props.visible) return
    nameError.value = false
    confirmingDelete.value = false
    form.name = props.segment?.name ?? ''
    form.seq = props.segment?.seq ?? props.nextSeq
    form.source_systems = props.segment?.source_systems ?? ''
    form.source_screens = props.segment?.source_screens ?? ''
    form.collection_scope = props.segment?.collection_scope ?? ''
    form.filters = props.segment?.filters ?? ''
    form.business_rules = props.segment?.business_rules ?? ''
    form.remarks = props.segment?.remarks ?? ''
    form.tech_main_table = props.segment?.tech_main_table ?? ''
    form.tech_joins = props.segment?.tech_joins ?? ''
    form.tech_conditions = props.segment?.tech_conditions ?? ''
  },
  { immediate: true },
)

const closeDrawer = () => {
  if (props.saving || props.deleting) return
  emit('update:visible', false)
}

const handleSave = () => {
  const trimmedName = form.name.trim()
  if (!trimmedName) {
    nameError.value = true
    return
  }
  nameError.value = false

  const payload: UpsertBasisSegmentPayload = {
    id: props.segment?.id,
    seq: form.seq,
    name: trimmedName,
    source_systems: form.source_systems.trim(),
    source_screens: form.source_screens.trim(),
    collection_scope: form.collection_scope.trim(),
    filters: form.filters.trim(),
    business_rules: form.business_rules.trim(),
    remarks: form.remarks.trim(),
    tech_main_table: form.tech_main_table.trim(),
    tech_joins: form.tech_joins.trim(),
    tech_conditions: form.tech_conditions.trim(),
  }

  emit('save', { segment: payload, segmentId: props.segment?.id })
}
</script>

<style scoped lang="less">
.segment-editor {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.form-grid {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.form-row-two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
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

.section-divider {
  margin-top: 4px;
  padding-top: 8px;
  border-top: 1px solid var(--td-component-stroke);
  font-size: var(--app-text-xs);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.editor-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--td-component-stroke);
}

.editor-footer__left,
.editor-footer__right,
.delete-confirm-inline {
  display: flex;
  align-items: center;
  gap: 6px;
}

.delete-confirm-text {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}
</style>
