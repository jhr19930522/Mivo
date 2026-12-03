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

    <section class="mcp-config-section" data-testid="member-mcp-config-panel">
      <div class="mcp-config-header">
        <div class="mcp-config-header__titlewrap">
          <h3>{{ t('memberApiKeys.mcpConfig.title') }}</h3>
          <p class="mcp-config-description">{{ t('memberApiKeys.mcpConfig.description') }}</p>
        </div>
      </div>

      <div class="mcp-accessible-spaces" data-testid="member-mcp-accessible-spaces">
        <div class="mcp-accessible-spaces__header">
          <div class="mcp-accessible-spaces__title-row">
            <span class="mcp-accessible-spaces__label">{{ t('memberApiKeys.accessibleSpaces.title') }}</span>
            <t-tag
              v-if="!spacesLoading && !spacesLoadError"
              size="small"
              variant="light"
              :theme="accessibleSpaces.length > 0 ? 'success' : 'warning'"
            >
              {{ t('memberApiKeys.accessibleSpaces.count', { count: accessibleSpaces.length }) }}
            </t-tag>
          </div>
          <t-button size="small" variant="text" :loading="spacesLoading" @click="loadAccessibleSpaces">
            <template #icon><t-icon name="refresh" /></template>
            {{ t('memberApiKeys.accessibleSpaces.refresh') }}
          </t-button>
        </div>
        <p class="mcp-accessible-spaces__hint">{{ t('memberApiKeys.accessibleSpaces.crossWorkspaceHint') }}</p>
        <div v-if="spacesLoading" class="mcp-accessible-spaces__state">
          <t-loading size="small" />
          <span>{{ t('memberApiKeys.accessibleSpaces.loading') }}</span>
        </div>
        <div v-else-if="spacesLoadError" class="mcp-accessible-spaces__state mcp-accessible-spaces__state--error">
          <span>{{ spacesLoadError }}</span>
          <t-button size="small" variant="outline" @click="loadAccessibleSpaces">{{ t('common.retry') }}</t-button>
        </div>
        <div v-else-if="accessibleSpaces.length === 0" class="mcp-accessible-spaces__empty" data-testid="member-mcp-accessible-spaces-empty">
          <t-icon name="info-circle-filled" />
          <span>{{ t('memberApiKeys.accessibleSpaces.empty') }}</span>
        </div>
        <div v-else class="mcp-accessible-spaces__list" data-testid="member-mcp-accessible-spaces-list">
          <div
            v-for="sp in accessibleSpaces"
            :key="sp.id"
            class="mcp-accessible-space-chip"
            :data-space-id="sp.id"
          >
            <span class="mcp-accessible-space-chip__name">{{ sp.name }}</span>
            <t-tag size="small" variant="light" theme="primary">
              {{ spaceTypeLabel(sp.space_type) }}
            </t-tag>
            <t-tag v-if="sp.tenant_name" size="small" variant="outline" theme="default">
              {{ sp.tenant_name }}
            </t-tag>
          </div>
        </div>
      </div>

      <div class="mcp-endpoint-row">
        <span class="mcp-endpoint-row__label">{{ t('memberApiKeys.mcpConfig.endpointUrlLabel') }}</span>
        <div class="mcp-endpoint-row__box">
          <code class="mcp-endpoint-row__url">{{ mcpEndpointUrl }}</code>
          <t-button size="small" variant="outline" @click="copyMcpEndpointUrl">
            <template #icon><t-icon name="file-copy" /></template>
            {{ t('common.copy') }}
          </t-button>
        </div>
      </div>

      <div class="mcp-tools-row">
        <span class="mcp-tools-row__label">{{ t('memberApiKeys.mcpConfig.toolsLabel') }}</span>
        <div class="mcp-tools-row__list">
          <t-tag v-for="toolName in phase1Tools" :key="toolName" size="small" variant="light" theme="primary">
            <code>{{ toolName }}</code>
          </t-tag>
        </div>
      </div>

      <p v-if="createdToken" class="mcp-token-status mcp-token-status--filled">
        <t-icon name="check-circle-filled" />
        {{ t('memberApiKeys.mcpConfig.tokenAutoFilled') }}
      </p>
      <p v-else class="mcp-token-status">
        {{ t('memberApiKeys.mcpConfig.placeholderHint') }}
      </p>

      <t-tabs v-model="activeAgentTab" size="medium" class="mcp-snippet-tabs">
        <t-tab-panel
          v-for="preset in mcpAgentPresets"
          :key="preset.id"
          :value="preset.id"
          :label="preset.label"
        >
          <div class="mcp-snippet-meta">
            <span class="mcp-snippet-desc">{{ t(`memberApiKeys.mcpConfig.agents.${preset.id}Desc`) }}</span>
            <code class="mcp-snippet-path">{{ preset.configPathHint }}</code>
          </div>
          <div class="mcp-code-box">
            <pre class="mcp-code-box__pre">{{ preset.snippet }}</pre>
            <t-button
              class="mcp-code-box__copy"
              size="small"
              variant="outline"
              :title="t('memberApiKeys.mcpConfig.copySnippet')"
              @click="copyAgentSnippet(preset.id)"
            >
              <template #icon><t-icon name="file-copy" /></template>
              {{ t('common.copy') }}
            </t-button>
          </div>
        </t-tab-panel>
      </t-tabs>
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
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  createMemberAPIKey,
  listMemberAPIKeyAccessibleSpaces,
  listMemberAPIKeys,
  revokeMemberAPIKey,
  type MemberAPIKey,
  type MemberAPIKeyAccessibleSpace,
  type MemberAPIKeyStatus,
} from '@/api/member-api-keys'
import { copyWithToast } from '@/utils/clipboard'
import {
  MIVO_MCP_PHASE1_TOOLS,
  buildMivoMcpAgentPresets,
  buildMivoMcpUrl,
  type MivoMcpAgentId,
} from './memberMcpSnippets'

const { t, locale } = useI18n()

const keys = ref<MemberAPIKey[]>([])
const loading = ref(true)
const loadError = ref('')
const accessibleSpaces = ref<MemberAPIKeyAccessibleSpace[]>([])
const spacesLoading = ref(true)
const spacesLoadError = ref('')
const createDialogVisible = ref(false)
const creating = ref(false)
const createdToken = ref('')
const activeAgentTab = ref<MivoMcpAgentId>('antigravity')
const phase1Tools = MIVO_MCP_PHASE1_TOOLS

const mcpEndpointUrl = computed(() => buildMivoMcpUrl())
const mcpAgentPresets = computed(() => buildMivoMcpAgentPresets(mcpEndpointUrl.value, createdToken.value))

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

const spaceTypeLabel = (spaceType: string) => {
  if (spaceType === 'public_plaza') return t('space.tier.publicPlaza')
  if (spaceType === 'personal_vault') return t('space.tier.personalVault')
  return t('space.tier.departmentProject')
}

const loadAccessibleSpaces = async () => {
  spacesLoading.value = true
  spacesLoadError.value = ''
  try {
    accessibleSpaces.value = await listMemberAPIKeyAccessibleSpaces()
  } catch (err) {
    spacesLoadError.value = errorMessage(err, t('memberApiKeys.accessibleSpaces.loadFailed'))
  } finally {
    spacesLoading.value = false
  }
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

const copyMcpEndpointUrl = async () => {
  await copyWithToast(
    mcpEndpointUrl.value,
    t('memberApiKeys.mcpConfig.endpointCopied'),
    t('memberApiKeys.mcpConfig.endpointCopyFailed'),
  )
}

const copyAgentSnippet = async (agentId: MivoMcpAgentId) => {
  const preset = mcpAgentPresets.value.find((item) => item.id === agentId)
  if (!preset) return
  await copyWithToast(
    preset.snippet,
    t('memberApiKeys.mcpConfig.copySuccess'),
    t('memberApiKeys.mcpConfig.copyFailed'),
  )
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
  void loadAccessibleSpaces()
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
    font-size: var(--app-text-2xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.section-description {
  margin: 6px 0 0;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.token-reveal-banner {
  padding: 14px 16px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-success-color-4);
  background: var(--td-success-color-1);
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
  color: var(--td-success-color-7);
}

.token-reveal-banner__warning {
  margin: 0;
  font-size: var(--app-text-sm);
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
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  font-family: monospace;
  font-size: var(--app-text-sm);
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
  border-radius: var(--app-radius-sm);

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
  font-size: var(--app-text-md);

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
  font-size: var(--app-text-sm);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
}

.api-key-meta,
.api-key-revoked-label {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  white-space: nowrap;
}

.create-scope-hint {
  margin: 8px 0 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.mcp-config-section {
  margin-top: 8px;
  padding: 16px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.mcp-config-header__titlewrap {
  h3 {
    margin: 0;
    font-size: var(--app-text-lg);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.mcp-config-description {
  margin: 4px 0 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.mcp-endpoint-row {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.mcp-endpoint-row__label,
.mcp-tools-row__label {
  font-size: var(--app-text-sm);
  font-weight: 500;
  color: var(--td-text-color-secondary);
}

.mcp-endpoint-row__box {
  display: flex;
  align-items: center;
  gap: 8px;
}

.mcp-endpoint-row__url {
  flex: 1;
  padding: 6px 10px;
  border-radius: var(--app-radius-xs);
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-secondarycontainer);
  font-family: monospace;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-primary);
  word-break: break-all;
}

.mcp-tools-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.mcp-tools-row__list {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.mcp-token-status {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  display: flex;
  align-items: center;
  gap: 6px;

  &--filled {
    color: var(--td-success-color-7);
    font-weight: 500;
  }
}

.mcp-snippet-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 8px;
}

.mcp-snippet-desc {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.mcp-snippet-path {
  font-family: monospace;
  font-size: var(--app-text-xs);
  padding: 2px 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
}

.mcp-code-box {
  position: relative;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
}

.mcp-code-box__pre {
  margin: 0;
  padding: 12px 96px 12px 12px;
  font-family: monospace;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
  color: var(--td-text-color-primary);
}

.mcp-code-box__copy {
  position: absolute;
  top: 8px;
  right: 8px;
}

.mcp-accessible-spaces {
  padding: 12px 14px;
  border-radius: var(--app-radius-sm);
  border: 1px solid var(--td-component-border);
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.mcp-accessible-spaces__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.mcp-accessible-spaces__title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.mcp-accessible-spaces__label {
  font-size: var(--app-text-md);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.mcp-accessible-spaces__hint {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.mcp-accessible-spaces__state {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);

  &--error {
    color: var(--td-error-color);
  }
}

.mcp-accessible-spaces__empty {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border-radius: var(--app-radius-sm);
  background: var(--td-warning-color-1);
  border: 1px solid var(--td-warning-color-3);
  color: var(--td-warning-color-7);
  font-size: var(--app-text-sm);
  line-height: 1.5;
}

.mcp-accessible-spaces__list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.mcp-accessible-space-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-border);
  font-size: var(--app-text-sm);
}

.mcp-accessible-space-chip__name {
  font-weight: 500;
  color: var(--td-text-color-primary);
}
</style>
