<template>
  <div class="permission-matrix">
    <div class="pm-header">
      <h4>{{ t('kg.dw.permMatrix') }}</h4>
      <p class="pm-desc">{{ t('kg.dw.permMatrixDesc') }}</p>
    </div>
    
    <div class="pm-matrix">
      <table class="pm-table">
        <thead>
          <tr>
            <th class="pm-user-col">{{ t('kg.dw.user') }}</th>
            <th v-for="role in roles" :key="role" class="pm-role-col">
              <t-tag size="small" :theme="roleTheme(role)" variant="light">{{ roleLabel(role) }}</t-tag>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="user in users" :key="user.id">
            <td class="pm-user-cell">
              <div class="pm-user-info">
                <span class="pm-user-name">{{ user.name }}</span>
                <span class="pm-user-type">{{ user.type === 'user' ? t('kg.dw.user') : t('kg.dw.group') }}</span>
              </div>
            </td>
            <td v-for="role in roles" :key="role" class="pm-role-cell">
              <div 
                class="pm-checkbox" 
                :class="{ 'is-checked': hasRole(user.id, role), 'is-disabled': !canEdit }"
                @click="canEdit && toggleRole(user.id, role)"
              >
                <svg v-if="hasRole(user.id, role)" class="pm-check" width="10" height="10" viewBox="0 0 16 16" fill="none">
                  <path d="M3 8.5L6.5 12L13 4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
              </div>
            </td>
          </tr>
          <tr v-if="!users.length">
            <td :colspan="roles.length + 1" class="pm-empty">{{ t('kg.common.empty') }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="pm-legend">
      <div class="pm-legend-item">
        <t-tag size="small" theme="primary" variant="light">{{ t('kg.dw.owner') }}</t-tag>
        <span>{{ t('kg.dw.ownerDesc') }}</span>
      </div>
      <div class="pm-legend-item">
        <t-tag size="small" theme="warning" variant="light">{{ t('kg.dw.editor') }}</t-tag>
        <span>{{ t('kg.dw.editorDesc') }}</span>
      </div>
      <div class="pm-legend-item">
        <t-tag size="small" theme="success" variant="light">{{ t('kg.dw.viewerRole') }}</t-tag>
        <span>{{ t('kg.dw.viewerDesc') }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useI18n } from 'vue-i18n';
import type { Grant } from '../api';

const { t } = useI18n();

const props = defineProps<{
  grants: Grant[];
  canEdit: boolean;
}>();

const emit = defineEmits<{
  (e: 'toggle', userId: string, role: string): void;
}>();

const roles = ['owner', 'editor', 'viewer'];

const users = computed(() => {
  const userMap = new Map<string, { id: string; name: string; type: string; roles: string[] }>();
  for (const g of props.grants) {
    const key = g.subjectId;
    if (!userMap.has(key)) {
      userMap.set(key, {
        id: g.subjectId,
        name: g.subjectName,
        type: g.subjectType,
        roles: []
      });
    }
    userMap.get(key)!.roles.push(g.role);
  }
  return Array.from(userMap.values());
});

function hasRole(userId: string, role: string): boolean {
  const user = users.value.find(u => u.id === userId);
  return user?.roles.includes(role) || false;
}

function toggleRole(userId: string, role: string) {
  emit('toggle', userId, role);
}

function roleTheme(role: string): string {
  return role === 'owner' ? 'primary' : role === 'editor' ? 'warning' : 'success';
}

function roleLabel(role: string): string {
  return role === 'owner' ? t('kg.dw.owner') : role === 'editor' ? t('kg.dw.editor') : t('kg.dw.viewerRole');
}
</script>

<style scoped>
.permission-matrix {
  padding: 16px;
}

.pm-header {
  margin-bottom: 16px;
}

.pm-header h4 {
  margin: 0 0 8px 0;
  font-size: 16px;
  font-weight: 500;
}

.pm-desc {
  margin: 0;
  font-size: 13px;
  color: #666;
}

.pm-matrix {
  overflow-x: auto;
  margin-bottom: 16px;
}

.pm-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

.pm-table th,
.pm-table td {
  padding: 12px;
  text-align: left;
  border-bottom: 1px solid #e0e0e0;
}

.pm-table th {
  background: #f5f5f5;
  font-weight: 500;
}

.pm-user-col {
  min-width: 200px;
}

.pm-role-col {
  width: 100px;
  /* 列头标签与单元格内复选框同左缘对齐(同 12px 单元格内边距) */
  text-align: left;
}

.pm-user-cell {
  display: flex;
  align-items: center;
}

.pm-user-info {
  display: flex;
  flex-direction: column;
}

.pm-user-name {
  font-weight: 500;
}

.pm-user-type {
  font-size: 12px;
  color: #999;
}

.pm-role-cell {
  text-align: left;
}

.pm-checkbox {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  border: 1px solid #c9cdd4;
  border-radius: 3px;
  background: #fff;
  cursor: pointer;
  transition: background-color 0.15s, border-color 0.15s;
}

.pm-checkbox:hover:not(.is-disabled) {
  border-color: #0052d9;
}

.pm-checkbox.is-checked {
  background: #0052d9;
  border-color: #0052d9;
}

.pm-checkbox.is-checked:hover:not(.is-disabled) {
  background: #4080ff;
  border-color: #4080ff;
}

.pm-check {
  display: block;
  color: #fff;
  animation: pm-check-in 0.15s ease-out;
}

@keyframes pm-check-in {
  from {
    transform: scale(0.4);
    opacity: 0;
  }
  to {
    transform: scale(1);
    opacity: 1;
  }
}

.pm-checkbox.is-disabled {
  cursor: not-allowed;
}

.pm-checkbox.is-disabled:not(.is-checked) {
  background: #f2f3f5;
  border-color: #e3e6eb;
}

.pm-checkbox.is-disabled.is-checked {
  background: #b5c7ff;
  border-color: #b5c7ff;
}

.pm-empty {
  text-align: center;
  color: #999;
  padding: 24px;
}

.pm-legend {
  display: flex;
  gap: 24px;
  padding: 12px;
  background: #f5f5f5;
  border-radius: 6px;
}

.pm-legend-item {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: #666;
}
</style>
