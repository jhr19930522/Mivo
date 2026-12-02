<template>
  <div class="member-api-keys" data-testid="member-api-keys-settings">
    <header class="section-header">
      <div class="section-header__top">
        <div class="section-header__titlewrap">
          <h2>{{ t('memberApiKeys.title') }}</h2>
        </div>
        <t-button size="small" theme="primary" @click="openCreateDialog">
          <template #icon><t-icon name="add" /></template>
          {{ t('memberApiKeys.create') }}
        </t-button>
      </div>
      <p class="section-description">{{ t('memberApiKeys.description') }}</p>
    </header>

    <div v-if="createdToken" class="token-reveal-banner" data-testid="member-api-key-reveal">
      <div class="token-reveal-banner__header">
        <span class="token-reveal-banner__title">
          <t-icon name="check-circle-filled" />
          {{ t('memberApiKeys.tokenCreatedTitle') }}
        </span>
        <t-button size="small" variant="text" @click="dismissCreatedToken">
          {{ t('common.close') }}
        </t-button>
      </div>
      <p class="token-reveal-banner__warning">{{ t('memberApiKeys.tokenShownOnceWarning') }}</p>
      <div class="token-reveal-banner__row">
        <code class="token-reveal-banner__value">{{ createdToken }}</code>
        <t-button size="small" theme="primary" variant="outline" @click="copyCreatedToken">
          <template #icon><t-icon name="file-copy" /></template>
          {{ t('common.copy') }}
        </t-button>
      </div>
    </div>

    <section class="keys-section">
      <div v-if="loading" class="keys-state">
        <t-loading size="small" />
        <span>{{ t('memberApiKeys.loading') }}</span>
      </div>
      <div v-else-if="loadError" class="keys-state keys-state--error">
        <span>{{ loadError }}</span>
        <t-button size="small" variant="outline" @click="load">{{ t('common.retry') }}</t-button>
      </div>
      <div v-else-if="keys.length === 0" class="keys-state keys-state--empty">
        <span>{{ t('memberApiKeys.empty') }}</span>
        <t-button size="small" variant="outline" @click="openCreateDialog">
          <template #icon><t-icon name="add" /></template>
          {{ t('memberApiKeys.create') }}
        </t-button>
      </div>
      <div v-else class="api-key-table-wrap">
        <table class="api-key-table">
          <thead>
            <tr>
              <th>{{ t('memberApiKeys.name') }}</th>
              <th>{{ t('memberApiKeys.prefix') }}</th>
              <th>{{ t('memberApiKeys.status') }}</th>
              <th>{{ t('memberApiKeys.lastUsed') }}</th>
              <th>{{ t('memberApiKeys.expiresAt') }}</th>
              <th>{{ t('memberApiKeys.createdAt') }}</th>
              <th class="api-key-table__actions-heading">{{ t('memberApiKeys.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in keys" :key="item.id">
              <td>
                <span class="api-key-name">{{ item.name }}</span>
              </td>
              <td>
                <code class="api-key-prefix">{{ item.key_prefix }}••••••••</code>
              </td>
              <td>
                <t-tag size="small" variant="light" :theme="statusTheme(item.status)">
                  {{ t(`memberApiKeys.statusLabels.${item.status}`) }}
                </t-tag>
              </td>
              <td>
                <span class="api-key-meta">
                  {{ item.last_used_at ? formatTime(item.last_used_at) : t('memberApiKeys.neverUsed') }}
                </span>
              </td>
              <td>
                <span class="api-key-meta">
                  {{ item.expires_at ? formatTime(item.expires_at) : t('memberApiKeys.neverExpires') }}
                </span>
              </td>
              <td>
                <time class="api-key-meta" :datetime="item.created_at">{{ formatTime(item.created_at) }}</time>
              </td>
              <td>
                <div class="api-key-table__actions">
                  <t-popconfirm
                    v-if="item.status !== 'revoked'"
                    :content="t('memberApiKeys.revokeConfirm', { name: item.name })"
                    :confirm-btn="{ content: t('memberApiKeys.revoke'), theme: 'danger' }"
                    :cancel-btn="{ content: t('common.cancel') }"
                    placement="bottom-right"
                    @confirm="handleRevoke(item)"
                  >
                    <t-button size="small" variant="text" theme="danger" @click.stop>
                      {{ t('memberApiKeys.revoke') }}
                    </t-button>
                  </t-popconfirm>
                  <span v-else class="api-key-revoked-label">
                    {{ item.revoked_at ? formatTime(item.revoked_at) : t('memberApiKeys.statusLabels.revoked') }}
                  </span>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <t-dialog
      v-model:visible="createDialogVisible"
      :header="t('memberApiKeys.create')"
      :confirm-btn="{ content: t('memberApiKeys.create'), loading: creating }"
      :cancel-btn="{ content: t('common.cancel') }"
      @confirm="handleCreate"
      @close="resetCreateForm"
    >
      <t-form label-align="top" @submit.prevent>
        <t-form-item :label="t('memberApiKeys.name')" required-mark>
          <t-input
            v-model="form.name"
            :maxlength="128"
            :placeholder="t('memberApiKeys.namePlaceholder')"
          />
        </t-form-item>
        <t-form-item :label="t('memberApiKeys.expiration')">
          <t-select v-model="form.expiryPreset">
            <t-option value="never" :label="t('memberApiKeys.expiryOptions.never')" />
            <t-option value="30" :label="t('memberApiKeys.expiryOptions.days30')" />
            <t-option value="90" :label="t('memberApiKeys.expiryOptions.days90')" />
            <t-option value="365" :label="t('memberApiKeys.expiryOptions.days365')" />
          </t-select>
        </t-form-item>
        <p class="create-scope-hint">{{ t('memberApiKeys.scopeHint') }}</p>
      </t-form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  createMemberAPIKey,
  listMemberAPIKeys,
  revokeMemberAPIKey,
  type MemberAPIKey,
  type MemberAPIKeyStatus,
} from '@/api/member-api-keys'
import { copyWithToast } from '@/utils/clipboard'

const { t, locale } = useI18n()

const keys = ref<MemberAPIKey[]>([])
const loading = ref(true)
const loadError = ref('')
const createDialogVisible = ref(false)
const creating = ref(false)
const createdToken = ref('')

const form = reactive({
  name: '',
  expiryPreset: 'never' as 'never' | '30' | '90' | '365',
})

const errorMessage = (err: any, fallback: string) =>
  err?.response?.data?.error?.message || err?.error?.message || err?.message || fallback

const formatTime = (iso: string) => {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? iso : date.toLocaleString(locale.value)
}

const statusTheme = (status: MemberAPIKeyStatus) => {
  if (status === 'active') return 'success'
  if (status === 'expired') return 'warning'
  return 'default'
}

const load = async () => {
  loading.value = true
  loadError.value = ''
  try {
    keys.value = await listMemberAPIKeys()
  } catch (err) {
    loadError.value = errorMessage(err, t('memberApiKeys.loadFailed'))
  } finally {
    loading.value = false
  }
}

const resetCreateForm = () => {
  form.name = ''
  form.expiryPreset = 'never'
}

const openCreateDialog = () => {
  resetCreateForm()
  createDialogVisible.value = true
}

const handleCreate = async () => {
  const trimmed = form.name.trim()
  if (!trimmed) {
    MessagePlugin.warning(t('memberApiKeys.nameRequired'))
    return
  }
  creating.value = true
  try {
    const payload: { name: string; expires_in_days?: number } = { name: trimmed }
    if (form.expiryPreset !== 'never') {
      payload.expires_in_days = Number(form.expiryPreset)
    }
    const created = await createMemberAPIKey(payload)
    const { token, ...metadata } = created
    createdToken.value = token
    keys.value = [metadata, ...keys.value]
    createDialogVisible.value = false
    resetCreateForm()
    MessagePlugin.success(t('memberApiKeys.createSuccess'))
  } catch (err) {
    MessagePlugin.error(errorMessage(err, t('memberApiKeys.createFailed')))
  } finally {
    creating.value = false
  }
}

const copyCreatedToken = async () => {
  if (!createdToken.value) return
  await copyWithToast(
    createdToken.value,
    t('memberApiKeys.copySuccess'),
    t('memberApiKeys.copyFailed'),
  )
}

const dismissCreatedToken = () => {
  createdToken.value = ''
}

const handleRevoke = async (item: MemberAPIKey) => {
  try {
    await revokeMemberAPIKey(item.id)
    const revokedAt = new Date().toISOString()
    keys.value = keys.value.map((k) =>
      k.id === item.id ? { ...k, status: 'revoked', revoked_at: revokedAt } : k,
    )
    MessagePlugin.success(t('memberApiKeys.revokeSuccess'))
  } catch (err) {
    MessagePlugin.error(errorMessage(err, t('memberApiKeys.revokeFailed')))
  }
}

onMounted(() => {
  void load()
})
</script>

<style scoped lang="less">
.member-api-keys {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.section-header__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;

  h2 {
    margin: 0;
    font-size: 18px;
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.section-description {
  margin: 6px 0 0;
  font-size: 13px;
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.token-reveal-banner {
  padding: 14px 16px;
  border-radius: var(--app-radius-sm, 6px);
  border: 1px solid var(--td-success-color-4, #87e8de);
  background: var(--td-success-color-1, #f0fff4);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.token-reveal-banner__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.token-reveal-banner__title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  color: var(--td-success-color-7, #007a45);
}

.token-reveal-banner__warning {
  margin: 0;
  font-size: 12px;
  color: var(--td-text-color-secondary);
}

.token-reveal-banner__row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.token-reveal-banner__value {
  flex: 1;
  padding: 8px 10px;
  border-radius: 4px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  font-family: monospace;
  font-size: 12px;
  word-break: break-all;
}

.keys-state {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 36px 16px;
  color: var(--td-text-color-secondary);
  border: 1px dashed var(--td-component-border);
  border-radius: var(--app-radius-sm, 6px);

  &--error {
    color: var(--td-error-color);
  }
}

.api-key-table-wrap {
  width: 100%;
  overflow-x: auto;
}

.api-key-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;

  th,
  td {
    padding: 10px 12px;
    border-bottom: 1px solid var(--td-component-border);
    text-align: left;
    vertical-align: middle;
  }

  th {
    font-weight: 500;
    color: var(--td-text-color-secondary);
    white-space: nowrap;
  }
}

.api-key-table__actions-heading {
  text-align: right;
}

.api-key-table__actions {
  display: flex;
  justify-content: flex-end;
}

.api-key-name {
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.api-key-prefix {
  font-family: monospace;
  font-size: 12px;
  padding: 2px 6px;
  border-radius: 4px;
  background: var(--td-bg-color-secondarycontainer);
}

.api-key-meta,
.api-key-revoked-label {
  font-size: 12px;
  color: var(--td-text-color-secondary);
  white-space: nowrap;
}

.create-scope-hint {
  margin: 8px 0 0;
  font-size: 12px;
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}
</style>
