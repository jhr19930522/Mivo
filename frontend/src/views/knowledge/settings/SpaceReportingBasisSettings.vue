<template>
  <div class="space-reporting-basis" data-testid="space-reporting-basis-settings">
    <div class="setting-row">
      <div class="setting-info">
        <label>{{ $t('basis.settings.roleLabel') }}</label>
        <p class="desc">{{ $t('basis.settings.roleDescription') }}</p>
        <p v-if="!canManage" class="hint">
          {{ $t('basis.settings.adminOnlyHint') }}
        </p>
      </div>
      <div class="setting-control">
        <t-radio-group
          :value="localRole"
          variant="default-filled"
          size="small"
          :disabled="!canManage"
          data-testid="space-reporting-basis-role"
          @change="handleRoleChange"
        >
          <t-radio-button value="">{{ $t('basis.settings.roleNone') }}</t-radio-button>
          <t-radio-button value="standard">{{ $t('basis.settings.roleStandard') }}</t-radio-button>
          <t-radio-button value="bank">{{ $t('basis.settings.roleBank') }}</t-radio-button>
        </t-radio-group>
      </div>
    </div>

    <div v-if="localRole === 'standard'" class="subsection">
      <p class="policy-note">{{ $t('basis.settings.roleStandardHint') }}</p>
    </div>

    <div v-if="localRole === 'bank'" class="subsection">
      <p class="policy-note">{{ $t('basis.settings.roleBankHint') }}</p>

      <!-- Confidential Source Bank section (ADR-0009: visible ONLY to Space Admin or System Admin) -->
      <div
        v-if="canManageSourceBank"
        class="source-bank-card"
        data-testid="space-source-bank-section"
      >
        <div class="source-bank-card__header">
          <div class="source-bank-card__title">
            <t-icon name="lock-on" size="14px" />
            <span>{{ $t('basis.settings.sourceBankTitle') }}</span>
          </div>
          <p class="source-bank-card__desc">{{ $t('basis.settings.sourceBankConfidentialHint') }}</p>
        </div>

        <p v-if="!isEditMode || !kbId" class="source-bank-card__create-hint">
          {{ $t('basis.settings.sourceBankSaveSpaceFirst') }}
        </p>

        <div v-else class="source-bank-card__body">
          <div v-if="loadingSourceBank" class="source-bank-loading">
            <t-loading size="small" />
            <span>{{ $t('basis.settings.sourceBankLoading') }}</span>
          </div>

          <template v-else>
            <label class="sb-field">
              <span class="sb-label is-required">{{ $t('basis.settings.sourceBankRealNameLabel') }}</span>
              <t-input
                v-model="realName"
                size="small"
                :maxlength="255"
                :placeholder="$t('basis.settings.sourceBankRealNamePlaceholder')"
                data-testid="source-bank-real-name"
              />
              <span v-if="realNameError" class="sb-error">
                {{ $t('basis.settings.sourceBankRealNameRequired') }}
              </span>
            </label>

            <div class="sb-field">
              <span class="sb-label">{{ $t('basis.settings.sourceBankAliasesLabel') }}</span>
              <div v-if="aliases.length > 0" class="sb-alias-chips">
                <span
                  v-for="alias in aliases"
                  :key="alias"
                  class="sb-alias-chip"
                  data-testid="source-bank-alias-chip"
                >
                  <span>{{ alias }}</span>
                  <button
                    type="button"
                    class="sb-alias-chip__remove"
                    :aria-label="$t('basis.settings.sourceBankRemoveAlias')"
                    @click="removeAlias(alias)"
                  >
                    ×
                  </button>
                </span>
              </div>
              <div class="sb-alias-input-row">
                <t-input
                  v-model="aliasDraft"
                  size="small"
                  :placeholder="$t('basis.settings.sourceBankAliasesPlaceholder')"
                  data-testid="source-bank-alias-input"
                  @enter="handleAddAliases"
                />
                <t-button
                  variant="outline"
                  size="small"
                  data-testid="source-bank-add-alias-btn"
                  @click="handleAddAliases"
                >
                  {{ $t('basis.settings.sourceBankAddAlias') }}
                </t-button>
              </div>
            </div>

            <div class="sb-actions">
              <t-button
                theme="primary"
                size="small"
                :loading="savingSourceBank"
                data-testid="source-bank-save-btn"
                @click="handleSaveSourceBank"
              >
                {{ $t('basis.settings.sourceBankSaveAction') }}
              </t-button>
            </div>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  getSourceBank,
  putSourceBank,
  type ReportingBasisConfig,
  type ReportingBasisRole,
} from '@/api/basis'
import {
  mergeCustomDeidentifyTerms,
  normalizeReportingBasisRole,
} from '../basis/basisState'

const props = withDefaults(
  defineProps<{
    kbId?: string
    isEditMode?: boolean
    reportingBasisConfig?: ReportingBasisConfig | null
    canManage: boolean
    canManageSourceBank: boolean
  }>(),
  {
    kbId: '',
    isEditMode: false,
    reportingBasisConfig: null,
    canManage: false,
    canManageSourceBank: false,
  },
)

const emit = defineEmits<{
  'update:reportingBasisConfig': [value: ReportingBasisConfig]
}>()

const { t } = useI18n()

const localRole = ref<ReportingBasisRole | ''>(
  normalizeReportingBasisRole(props.reportingBasisConfig?.role),
)
const realName = ref('')
const aliases = ref<string[]>([])
const aliasDraft = ref('')
const realNameError = ref(false)
const loadingSourceBank = ref(false)
const savingSourceBank = ref(false)
let sourceBankRequestSeq = 0

watch(
  () => props.reportingBasisConfig?.role,
  (nextRole) => {
    localRole.value = normalizeReportingBasisRole(nextRole)
  },
)

const loadSourceBank = async () => {
  const seq = ++sourceBankRequestSeq
  if (!props.isEditMode || !props.kbId || localRole.value !== 'bank' || !props.canManageSourceBank) {
    loadingSourceBank.value = false
    return
  }
  loadingSourceBank.value = true
  realNameError.value = false
  try {
    const res = await getSourceBank(props.kbId)
    if (seq !== sourceBankRequestSeq) return
    realName.value = res?.data?.real_name ?? ''
    aliases.value = Array.isArray(res?.data?.aliases) ? [...res.data.aliases] : []
  } catch {
    if (seq !== sourceBankRequestSeq) return
    realName.value = ''
    aliases.value = []
  } finally {
    if (seq === sourceBankRequestSeq) {
      loadingSourceBank.value = false
    }
  }
}

watch(
  () => [props.kbId, props.isEditMode, localRole.value, props.canManageSourceBank],
  () => {
    void loadSourceBank()
  },
  { immediate: true },
)

const handleRoleChange = (value: string | number | boolean) => {
  if (!props.canManage) return
  const normalized = normalizeReportingBasisRole(String(value))
  localRole.value = normalized
  emit('update:reportingBasisConfig', { role: normalized })
}

const handleAddAliases = () => {
  if (!aliasDraft.value.trim()) return
  aliases.value = mergeCustomDeidentifyTerms(aliases.value, aliasDraft.value)
  aliasDraft.value = ''
}

const removeAlias = (target: string) => {
  aliases.value = aliases.value.filter((item) => item !== target)
}

const handleSaveSourceBank = async () => {
  if (!props.kbId || !props.canManageSourceBank || savingSourceBank.value) return
  if (aliasDraft.value.trim()) {
    handleAddAliases()
  }
  const trimmed = realName.value.trim()
  if (!trimmed) {
    realNameError.value = true
    return
  }
  realNameError.value = false
  savingSourceBank.value = true
  try {
    const res = await putSourceBank(props.kbId, {
      real_name: trimmed,
      aliases: [...aliases.value],
    })
    if (res?.data) {
      realName.value = res.data.real_name ?? trimmed
      aliases.value = Array.isArray(res.data.aliases) ? [...res.data.aliases] : [...aliases.value]
    }
    MessagePlugin?.success?.(t('basis.settings.sourceBankSaveSuccess'))
  } catch (error: any) {
    MessagePlugin?.error?.(error?.message || t('basis.settings.sourceBankSaveFailed'))
  } finally {
    savingSourceBank.value = false
  }
}
</script>

<style scoped lang="less">
.space-reporting-basis {
  border-bottom: 1px solid var(--td-component-stroke);
}

.setting-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  padding: 16px 0;
  gap: 16px;
}

.setting-info {
  flex: 1;
  min-width: 0;

  label {
    font-size: var(--app-text-lg);
    font-weight: 500;
    color: var(--td-text-color-primary);
    display: block;
    margin-bottom: 4px;
  }

  .desc {
    font-size: var(--app-text-md);
    color: var(--td-text-color-secondary);
    margin: 0;
    line-height: 1.5;
  }

  .hint {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-placeholder);
    margin: 6px 0 0;
  }
}

.setting-control {
  flex: none;
  display: flex;
  align-items: center;
}

.subsection {
  margin-bottom: 12px;
  padding: 12px 16px;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.policy-note {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.source-bank-card {
  padding: 12px 14px;
  border: 1px solid var(--td-warning-color-3);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 10px;

  &__header {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  &__title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: var(--app-text-sm);
    font-weight: 600;
    color: var(--td-warning-color-7);
  }

  &__desc,
  &__create-hint {
    margin: 0;
    font-size: var(--app-text-xs);
    color: var(--td-text-color-secondary);
    line-height: 1.5;
  }

  &__body {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
}

.source-bank-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.sb-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.sb-label {
  font-size: var(--app-text-xs);
  font-weight: 500;
  color: var(--td-text-color-secondary);

  &.is-required::after {
    content: ' *';
    color: var(--td-error-color);
  }
}

.sb-error {
  font-size: var(--app-text-xs);
  color: var(--td-error-color);
}

.sb-alias-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.sb-alias-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-1);
  color: var(--td-brand-color-7);
  font-size: var(--app-text-xs);

  &__remove {
    border: 0;
    background: transparent;
    color: inherit;
    cursor: pointer;
    padding: 0;
    font-size: var(--app-text-md);
    line-height: 1;
  }
}

.sb-alias-input-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.sb-actions {
  display: flex;
  justify-content: flex-end;
}
</style>
