<template>
  <div class="tag-dictionary-settings">
    <header class="section-header">
      <div class="section-header__top">
        <h2>{{ t('tagDictionary.title') }}</h2>
      </div>
      <p class="section-description">{{ t('tagDictionary.description') }}</p>
    </header>

    <!-- Global External LLM Credential Card -->
    <section class="td-card">
      <div class="td-card__header">
        <div>
          <h3>{{ t('tagDictionary.llm.title') }}</h3>
          <p class="td-card__desc">{{ t('tagDictionary.llm.description') }}</p>
        </div>
        <t-tag
          size="small"
          variant="light"
          :theme="llmStatus.configured ? 'success' : 'warning'"
        >
          {{ llmStatus.configured ? t('tagDictionary.llm.statusConfigured') : t('tagDictionary.llm.statusNotConfigured') }}
        </t-tag>
      </div>

      <div class="td-presets-row">
        <span class="td-presets-row__label">{{ t('tagDictionary.llm.presetsLabel') }}</span>
        <div class="td-presets-row__list">
          <button
            v-for="preset in AUTO_TAG_LLM_PRESETS"
            :key="preset.id"
            type="button"
            class="td-preset-chip"
            :class="{ 'td-preset-chip--active': activeLLMPreset?.id === preset.id }"
            @click="selectLLMPreset(preset.id)"
          >
            {{ t(preset.labelKey) }}
          </button>
        </div>
        <a
          v-if="activeLLMPreset?.docsUrl"
          :href="activeLLMPreset.docsUrl"
          target="_blank"
          rel="noopener noreferrer"
          class="td-preset-doc-link"
        >
          {{ t('tagDictionary.llm.presetDocsLink') }}
          <t-icon name="jump" size="12px" />
        </a>
      </div>

      <div class="td-llm-grid">
        <div class="td-field">
          <label>{{ t('tagDictionary.llm.baseUrlLabel') }}</label>
          <t-input
            v-model="llmForm.baseUrl"
            :placeholder="t('tagDictionary.llm.baseUrlPlaceholder')"
            clearable
          />
        </div>
        <div class="td-field">
          <label>{{ t('tagDictionary.llm.modelNameLabel') }}</label>
          <t-input
            v-model="llmForm.modelName"
            :placeholder="t('tagDictionary.llm.modelNamePlaceholder')"
            clearable
          />
        </div>
        <div class="td-field td-field--full">
          <div class="td-field__label-row">
            <label>{{ t('tagDictionary.llm.apiKeyLabel') }}</label>
            <span v-if="llmStatus.hasApiKey && llmStatus.maskedKey" class="td-secret-badge">
              {{ t('tagDictionary.llm.currentKeyLabel', { masked: llmStatus.maskedKey }) }}
            </span>
          </div>
          <t-input
            v-model="llmForm.apiKeyInput"
            type="password"
            autocomplete="new-password"
            :placeholder="llmStatus.hasApiKey ? t('tagDictionary.llm.apiKeyKeepPlaceholder') : (activeLLMPreset?.apiKeyPlaceholder || t('tagDictionary.llm.apiKeyPlaceholder'))"
            clearable
          />
          <div v-if="llmStatus.hasApiKey" class="td-field__hint-row">
            <t-checkbox v-model="llmForm.clearApiKey">
              {{ t('tagDictionary.llm.clearApiKey') }}
            </t-checkbox>
          </div>
        </div>
      </div>

      <div class="td-card__footer">
        <span class="td-compliance-hint">{{ t('tagDictionary.llm.complianceHint') }}</span>
        <t-button theme="primary" size="small" :loading="savingLLM" @click="saveLLMConfig">
          {{ t('common.save') }}
        </t-button>
      </div>
    </section>

    <!-- Global Tag Dictionary Table Card -->
    <section class="td-card">
      <div class="td-card__header">
        <div>
          <h3>{{ t('tagDictionary.dictionary.title') }}</h3>
          <p class="td-card__desc">{{ t('tagDictionary.dictionary.description') }}</p>
        </div>
        <t-button size="small" theme="primary" @click="openCreate">
          <template #icon><t-icon name="add" /></template>
          {{ t('tagDictionary.dictionary.create') }}
        </t-button>
      </div>

      <div class="td-toolbar">
        <t-input
          v-model="searchKeyword"
          size="small"
          clearable
          class="td-toolbar__search"
          :placeholder="t('tagDictionary.dictionary.searchPlaceholder')"
          @clear="searchKeyword = ''"
        >
          <template #prefix-icon><t-icon name="search" size="14px" /></template>
        </t-input>
        <t-select
          v-if="availableCategories.length > 0"
          v-model="selectedCategory"
          size="small"
          clearable
          class="td-toolbar__category"
          :placeholder="t('tagDictionary.dictionary.allCategories')"
          @clear="selectedCategory = ''"
        >
          <t-option v-for="cat in availableCategories" :key="cat" :value="cat" :label="cat" />
        </t-select>
      </div>

      <div v-if="loadingEntries" class="td-state">
        <t-loading size="small" />
        <span>{{ t('common.loading') }}</span>
      </div>
      <div v-else-if="filteredEntries.length === 0" class="td-state td-state--empty">
        <span>{{ t('tagDictionary.dictionary.empty') }}</span>
      </div>
      <div v-else class="td-table-wrap">
        <table class="td-table">
          <thead>
            <tr>
              <th>{{ t('tagDictionary.dictionary.colName') }}</th>
              <th>{{ t('tagDictionary.dictionary.colCategory') }}</th>
              <th>{{ t('tagDictionary.dictionary.colDescription') }}</th>
              <th class="td-table__actions-col">{{ t('tagDictionary.dictionary.colActions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in filteredEntries" :key="entry.id">
              <td>
                <span class="td-tag-pill">
                  <span
                    class="td-color-dot"
                    :style="{ backgroundColor: entry.color || '#1677ff' }"
                  />
                  <span>{{ entry.name }}</span>
                </span>
              </td>
              <td>
                <t-tag v-if="entry.category" size="small" variant="light">{{ entry.category }}</t-tag>
                <span v-else class="td-muted">—</span>
              </td>
              <td>
                <span class="td-desc-text">{{ entry.description || '—' }}</span>
              </td>
              <td>
                <div class="td-table__actions">
                  <t-button
                    shape="square"
                    variant="text"
                    size="small"
                    :title="t('common.edit')"
                    @click="openEdit(entry)"
                  >
                    <t-icon name="edit" />
                  </t-button>
                  <t-popconfirm
                    :content="t('tagDictionary.dictionary.deleteConfirm', { name: entry.name })"
                    :confirm-btn="{ content: t('common.delete'), theme: 'danger' }"
                    :cancel-btn="{ content: t('common.cancel') }"
                    placement="bottom-right"
                    @confirm="removeEntry(entry)"
                  >
                    <t-button
                      shape="square"
                      variant="text"
                      theme="danger"
                      size="small"
                      :title="t('common.delete')"
                    >
                      <t-icon name="delete" />
                    </t-button>
                  </t-popconfirm>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <SettingDrawer
      :visible="drawerVisible"
      :title="editingEntry ? t('tagDictionary.dictionary.editTitle') : t('tagDictionary.dictionary.create')"
      :description="t('tagDictionary.dictionary.drawerDesc')"
      icon="discount"
      width="480px"
      :min-width="400"
      :max-width="720"
      storage-key="setting-drawer:width:tag-dictionary-entry"
      :close-on-overlay-click="false"
      :confirm-text="t('common.save')"
      :confirm-loading="savingEntry"
      @update:visible="drawerVisible = $event"
      @confirm="saveEntry"
    >
      <div class="td-drawer-form">
        <div class="td-field">
          <label>{{ t('tagDictionary.dictionary.colName') }} *</label>
          <t-input
            v-model="entryForm.name"
            :maxlength="128"
            :placeholder="t('tagDictionary.dictionary.namePlaceholder')"
          />
        </div>
        <div class="td-field">
          <label>{{ t('tagDictionary.dictionary.colCategory') }}</label>
          <t-input
            v-model="entryForm.category"
            :maxlength="64"
            :placeholder="t('tagDictionary.dictionary.categoryPlaceholder')"
          />
        </div>
        <div class="td-field">
          <label>{{ t('tagDictionary.dictionary.colColor') }}</label>
          <div class="td-color-swatches">
            <button
              v-for="color in TAG_DICTIONARY_PRESET_COLORS"
              :key="color"
              type="button"
              class="td-swatch"
              :class="{ active: entryForm.color === color }"
              :style="{ backgroundColor: color }"
              :aria-label="color"
              @click="entryForm.color = color"
            />
            <t-input
              v-model="entryForm.color"
              size="small"
              class="td-color-input"
              placeholder="#1677ff"
              :maxlength="32"
            />
          </div>
        </div>
        <div class="td-field">
          <label>{{ t('tagDictionary.dictionary.colDescription') }}</label>
          <t-textarea
            v-model="entryForm.description"
            :maxlength="1000"
            :autosize="{ minRows: 3, maxRows: 6 }"
            :placeholder="t('tagDictionary.dictionary.descriptionPlaceholder')"
          />
        </div>
      </div>
    </SettingDrawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import {
  createTagDictionaryEntry,
  deleteTagDictionaryEntry,
  getAutoTagLLMConfig,
  listAdminTagDictionary,
  updateAutoTagLLMConfig,
  updateTagDictionaryEntry,
} from '@/api/system'
import {
  applyAutoTagLLMPreset,
  AUTO_TAG_LLM_PRESETS,
  buildAutoTagLLMUpdatePayload,
  filterTagDictionaryEntries,
  matchAutoTagLLMPreset,
  TAG_DICTIONARY_PRESET_COLORS,
  validateTagDictionaryForm,
  type AutoTagLLMPresetId,
  type TagDictionaryEntry,
} from './tagDictionaryState'

const { t } = useI18n()

const entries = ref<TagDictionaryEntry[]>([])
const loadingEntries = ref(false)
const searchKeyword = ref('')
const selectedCategory = ref('')

const drawerVisible = ref(false)
const savingEntry = ref(false)
const editingEntry = ref<TagDictionaryEntry | null>(null)
const entryForm = reactive({
  name: '',
  color: '#1677ff',
  category: '',
  description: '',
})

const savingLLM = ref(false)
const llmStatus = reactive({
  hasApiKey: false,
  maskedKey: '',
  configured: false,
})
const llmForm = reactive({
  baseUrl: '',
  modelName: '',
  apiKeyInput: '',
  clearApiKey: false,
})

const activeLLMPreset = computed(() => matchAutoTagLLMPreset(llmForm.baseUrl))

function selectLLMPreset(presetId: AutoTagLLMPresetId) {
  const next = applyAutoTagLLMPreset(llmForm, presetId)
  llmForm.baseUrl = next.baseUrl
  llmForm.modelName = next.modelName
}

const availableCategories = computed(() => {
  const set = new Set<string>()
  for (const e of entries.value) {
    const cat = (e.category || '').trim()
    if (cat) set.add(cat)
  }
  return Array.from(set).sort()
})

const filteredEntries = computed(() =>
  filterTagDictionaryEntries(entries.value, searchKeyword.value, selectedCategory.value),
)

async function loadEntries() {
  loadingEntries.value = true
  try {
    const res = await listAdminTagDictionary()
    entries.value = Array.isArray(res?.data) ? res.data : []
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    loadingEntries.value = false
  }
}

async function loadLLMConfig() {
  try {
    const res = await getAutoTagLLMConfig()
    const cfg = res?.data
    if (!cfg) return
    llmForm.baseUrl = cfg.base_url || ''
    llmForm.modelName = cfg.model_name || ''
    llmForm.apiKeyInput = ''
    llmForm.clearApiKey = false
    llmStatus.hasApiKey = !!cfg.has_api_key
    llmStatus.maskedKey = cfg.api_key || ''
    llmStatus.configured = !!cfg.configured
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  }
}

async function saveLLMConfig() {
  const checked = buildAutoTagLLMUpdatePayload(llmForm)
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }
  savingLLM.value = true
  try {
    const res = await updateAutoTagLLMConfig(checked.payload)
    const cfg = res?.data
    if (cfg) {
      llmForm.baseUrl = cfg.base_url || ''
      llmForm.modelName = cfg.model_name || ''
      llmForm.apiKeyInput = ''
      llmForm.clearApiKey = false
      llmStatus.hasApiKey = !!cfg.has_api_key
      llmStatus.maskedKey = cfg.api_key || ''
      llmStatus.configured = !!cfg.configured
    }
    MessagePlugin.success(t('tagDictionary.llm.saveSuccess'))
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    savingLLM.value = false
  }
}

function openCreate() {
  editingEntry.value = null
  entryForm.name = ''
  entryForm.color = TAG_DICTIONARY_PRESET_COLORS[0]
  entryForm.category = ''
  entryForm.description = ''
  drawerVisible.value = true
}

function openEdit(entry: TagDictionaryEntry) {
  editingEntry.value = entry
  entryForm.name = entry.name || ''
  entryForm.color = entry.color || TAG_DICTIONARY_PRESET_COLORS[0]
  entryForm.category = entry.category || ''
  entryForm.description = entry.description || ''
  drawerVisible.value = true
}

async function saveEntry() {
  const checked = validateTagDictionaryForm(entryForm)
  if (!checked.valid || !checked.payload) {
    MessagePlugin.warning(t(checked.errorKey || 'common.operationFailed'))
    return
  }
  savingEntry.value = true
  try {
    if (editingEntry.value) {
      await updateTagDictionaryEntry(editingEntry.value.id, checked.payload)
      MessagePlugin.success(t('tagDictionary.dictionary.updateSuccess'))
    } else {
      await createTagDictionaryEntry(checked.payload)
      MessagePlugin.success(t('tagDictionary.dictionary.createSuccess'))
    }
    drawerVisible.value = false
    await loadEntries()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  } finally {
    savingEntry.value = false
  }
}

async function removeEntry(entry: TagDictionaryEntry) {
  try {
    await deleteTagDictionaryEntry(entry.id)
    MessagePlugin.success(t('tagDictionary.dictionary.deleteSuccess'))
    await loadEntries()
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('common.operationFailed'))
  }
}

onMounted(() => {
  void loadLLMConfig()
  void loadEntries()
})
</script>

<style scoped lang="less">
.tag-dictionary-settings {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.section-header {
  h2 {
    margin: 0 0 6px;
    font-size: var(--app-text-3xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
  .section-description {
    margin: 0;
    font-size: var(--app-text-base);
    color: var(--td-text-color-secondary);
  }
}

.td-card {
  padding: 18px 20px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.td-card__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  h3 {
    margin: 0 0 4px;
    font-size: var(--app-text-xl);
    font-weight: 600;
    color: var(--td-text-color-primary);
  }
}

.td-card__desc {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.td-presets-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.td-presets-row__label {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
  flex-shrink: 0;
}

.td-presets-row__list {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.td-preset-chip {
  padding: 4px 10px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-xs);
  line-height: 1.4;
  cursor: pointer;
  transition: border-color var(--app-motion-fast) ease, background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;
  &:hover {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
  &--active {
    border-color: var(--td-brand-color);
    background: var(--td-brand-color-light);
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.td-preset-doc-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-xs);
  color: var(--td-brand-color);
  text-decoration: none;
  margin-left: auto;
  &:hover {
    text-decoration: underline;
  }
}

.td-llm-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}

.td-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  label {
    font-size: var(--app-text-md);
    font-weight: 500;
    color: var(--td-text-color-primary);
  }
}

.td-field--full {
  grid-column: 1 / -1;
}

.td-field__label-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.td-secret-badge {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
  font-family: monospace;
}

.td-field__hint-row {
  margin-top: 2px;
}

.td-card__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--td-component-stroke);
}

.td-compliance-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);
}

.td-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
}

.td-toolbar__search {
  max-width: 280px;
}

.td-toolbar__category {
  max-width: 200px;
}

.td-state {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 28px 12px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);
}

.td-table-wrap {
  overflow-x: auto;
}

.td-table {
  width: 100%;
  border-collapse: collapse;
  th, td {
    padding: 10px 12px;
    text-align: left;
    border-bottom: 1px solid var(--td-component-stroke);
    font-size: var(--app-text-md);
  }
  th {
    color: var(--td-text-color-secondary);
    font-weight: 500;
    font-size: var(--app-text-sm);
  }
}

.td-table__actions-col {
  width: 96px;
  text-align: right;
}

.td-table__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
}

.td-tag-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.td-color-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  flex-shrink: 0;
}

.td-desc-text {
  color: var(--td-text-color-secondary);
}

.td-muted {
  color: var(--td-text-color-placeholder);
}

.td-drawer-form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.td-color-swatches {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.td-swatch {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  border: 2px solid transparent;
  cursor: pointer;
  padding: 0;
  &.active {
    border-color: var(--td-text-color-primary);
    transform: scale(1.1);
  }
}

.td-color-input {
  width: 112px;
}
</style>
