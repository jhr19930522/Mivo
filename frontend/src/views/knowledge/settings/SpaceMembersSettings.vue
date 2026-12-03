<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  listSpaceMembers,
  upsertSpaceMember,
  updateSpaceMemberRole,
  removeSpaceMember,
  type SpaceMember,
} from '@/api/space/members';
import type { SpaceRole, SpaceType } from '@/utils/kbPermission';

const props = defineProps<{
  spaceId: string;
  spaceType?: SpaceType | string;
  canManage: boolean;
}>();

const { t } = useI18n();

const members = ref<SpaceMember[]>([]);
const loading = ref(false);
const submitting = ref(false);
const memberIdentifier = ref('');
const newMemberRole = ref<SpaceRole>('viewer');

const isPersonalVault = computed(() => props.spaceType === 'personal_vault');

const roleOptions = computed<Array<{ value: SpaceRole; label: string }>>(() => [
  { value: 'space_admin', label: t('space.role.space_admin') },
  { value: 'editor', label: t('space.role.editor') },
  { value: 'contributor', label: t('space.role.contributor') },
  { value: 'viewer', label: t('space.role.viewer') },
]);

const roleLabel = (role: SpaceRole): string => {
  const found = roleOptions.value.find((opt) => opt.value === role);
  return found ? found.label : role;
};

const loadMembers = async () => {
  if (!props.spaceId) return;
  loading.value = true;
  try {
    const res = await listSpaceMembers(props.spaceId);
    members.value = Array.isArray(res?.data) ? res.data : [];
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('space.members.loadFailed'));
  } finally {
    loading.value = false;
  }
};

const handleAddMember = async () => {
  const raw = memberIdentifier.value.trim();
  if (!raw || !props.spaceId || !props.canManage || isPersonalVault.value) return;
  submitting.value = true;
  try {
    const payload = raw.includes('@')
      ? { email: raw, role: newMemberRole.value }
      : { user_id: raw, role: newMemberRole.value };
    await upsertSpaceMember(props.spaceId, payload);
    memberIdentifier.value = '';
    MessagePlugin.success(t('space.members.addSuccess'));
    await loadMembers();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('space.members.addFailed'));
  } finally {
    submitting.value = false;
  }
};

const handleRoleChange = async (member: SpaceMember, role: SpaceRole) => {
  if (!props.spaceId || !props.canManage || member.role === role) return;
  try {
    await updateSpaceMemberRole(props.spaceId, member.user_id, role);
    member.role = role;
    MessagePlugin.success(t('space.members.roleUpdated'));
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('space.members.roleUpdateFailed'));
    await loadMembers();
  }
};

const handleRemove = async (member: SpaceMember) => {
  if (!props.spaceId || !props.canManage) return;
  try {
    await removeSpaceMember(props.spaceId, member.user_id);
    members.value = members.value.filter((m) => m.user_id !== member.user_id);
    MessagePlugin.success(t('space.members.removeSuccess'));
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('space.members.removeFailed'));
  }
};

watch(
  () => props.spaceId,
  () => {
    void loadMembers();
  },
);

onMounted(() => {
  void loadMembers();
});
</script>

<template>
  <div class="space-members-panel">
    <div class="space-members-header">
      <h3 class="space-members-title">{{ t('space.members.title') }}</h3>
      <p class="space-members-desc">{{ t('space.members.description') }}</p>
    </div>

    <t-alert v-if="isPersonalVault" theme="info" :message="t('space.members.personalVaultNotice')" />

    <template v-else>
      <div v-if="canManage" class="space-members-add-row">
        <t-input
          v-model="memberIdentifier"
          class="space-members-input"
          :placeholder="t('space.members.identifierPlaceholder')"
          clearable
          @enter="handleAddMember"
        />
        <t-select v-model="newMemberRole" class="space-members-role-select">
          <t-option v-for="opt in roleOptions" :key="opt.value" :value="opt.value" :label="opt.label" />
        </t-select>
        <t-button
          theme="primary"
          :loading="submitting"
          :disabled="!memberIdentifier.trim()"
          @click="handleAddMember"
        >
          {{ t('space.members.addButton') }}
        </t-button>
      </div>

      <div v-if="loading && members.length === 0" class="space-members-loading">
        <t-loading size="small" />
      </div>

      <div v-else-if="members.length === 0" class="space-members-empty">
        <t-empty :description="t('space.members.empty')" />
      </div>

      <div v-else class="space-members-list">
        <div v-for="member in members" :key="member.user_id" class="space-member-row">
          <div class="space-member-identity">
            <span class="space-member-name">{{ member.username || member.email || member.user_id }}</span>
            <span v-if="member.email" class="space-member-email">{{ member.email }}</span>
          </div>
          <div class="space-member-controls">
            <t-select
              v-if="canManage"
              size="small"
              class="space-member-role-inline"
              :value="member.role"
              @change="(val: any) => handleRoleChange(member, val as SpaceRole)"
            >
              <t-option v-for="opt in roleOptions" :key="opt.value" :value="opt.value" :label="opt.label" />
            </t-select>
            <t-tag v-else size="small" variant="light">{{ roleLabel(member.role) }}</t-tag>

            <t-popconfirm
              v-if="canManage"
              theme="warning"
              :content="t('space.members.removeConfirm', { name: member.username || member.email || member.user_id })"
              @confirm="handleRemove(member)"
            >
              <t-button variant="text" theme="danger" size="small">
                {{ t('common.delete') }}
              </t-button>
            </t-popconfirm>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped lang="less">
.space-members-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.space-members-header {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.space-members-title {
  margin: 0;
  font-size: var(--app-text-xl);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.space-members-desc {
  margin: 0;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
}

.space-members-add-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.space-members-input {
  flex: 1;
}

.space-members-role-select {
  width: 150px;
}

.space-members-list {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  overflow: hidden;
}

.space-member-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--td-component-border);

  &:last-child {
    border-bottom: none;
  }
}

.space-member-identity {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.space-member-name {
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.space-member-email {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.space-member-controls {
  display: flex;
  align-items: center;
  gap: 8px;
}

.space-member-role-inline {
  width: 140px;
}

.space-members-loading,
.space-members-empty {
  padding: 24px 0;
  text-align: center;
}
</style>
