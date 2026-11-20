<template>
  <div class="license-settings">
    <h3 class="license-settings__title">{{ $t('settings.license.title') }}</h3>
    <p class="license-settings__desc">{{ $t('settings.license.description') }}</p>

    <div class="license-settings__card">
      <div class="license-settings__row">
        <span class="license-settings__label">{{ $t('license.statusLabel') }}</span>
        <t-tag :theme="statusTagTheme" variant="light-outline">{{ statusText }}</t-tag>
      </div>
      <div v-if="status?.customer" class="license-settings__row">
        <span class="license-settings__label">{{ $t('license.customerLabel') }}</span>
        <span>{{ status.customer }}</span>
      </div>
      <div v-if="status?.license_id" class="license-settings__row">
        <span class="license-settings__label">License ID</span>
        <span class="license-settings__mono">{{ status.license_id }}</span>
      </div>
      <div v-if="status?.expires_at" class="license-settings__row">
        <span class="license-settings__label">{{ $t('license.expiresLabel') }}</span>
        <span>{{ expiresText }}</span>
      </div>
    </div>

    <div class="license-settings__import">
      <h4>{{ $t('settings.license.importTitle') }}</h4>
      <p class="license-settings__hint">{{ $t('settings.license.importHint') }}</p>
      <t-textarea
        v-model="licenseCode"
        :placeholder="$t('settings.license.importPlaceholder')"
        :autosize="{ minRows: 4, maxRows: 8 }"
      />
      <t-button
        theme="primary"
        class="license-settings__submit"
        :loading="importing"
        :disabled="!licenseCode.trim()"
        @click="onImport"
      >
        {{ $t('settings.license.importAction') }}
      </t-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getLicenseStatus, importLicense } from '@/api/license'
import { useLicenseStore } from '@/stores/license'

const { t } = useI18n()
const licenseStore = useLicenseStore()
const status = computed(() => licenseStore.status)
const licenseCode = ref('')
const importing = ref(false)

const statusText = computed(() => {
  switch (status.value?.status) {
    case 'active':
      return t('license.statusActive')
    case 'expired':
      return t('license.statusExpired')
    case 'machine_mismatch':
      return t('license.statusMachineMismatch')
    case 'clock_rollback':
      return t('license.statusClockRollback')
    case 'machine_unknown':
      return t('license.statusMachineUnknown')
    case 'not_yet_valid':
      return t('license.statusNotYetValid')
    default:
      return t('license.statusUnlicensed')
  }
})

const statusTagTheme = computed<'success' | 'danger' | 'warning'>(() => {
  if (status.value?.licensed) return 'success'
  switch (status.value?.status) {
    case 'expired':
    case 'machine_mismatch':
    case 'clock_rollback':
    case 'machine_unknown':
      return 'danger'
    default:
      return 'warning'
  }
})

const expiresText = computed(() => {
  if (!status.value?.expires_at) return t('settings.license.neverExpires')
  const date = new Date(status.value.expires_at)
  return `${date.toLocaleString()}（${t('license.daysLeft')}: ${status.value.days_left}）`
})

async function onImport(): Promise<void> {
  const code = licenseCode.value.trim()
  if (!code) return
  importing.value = true
  try {
    await importLicense(code)
    await licenseStore.refresh()
    licenseCode.value = ''
    MessagePlugin.success(t('settings.license.importSuccess'))
  } catch (error: any) {
    MessagePlugin.error(error?.message || t('settings.license.importFailed'))
  } finally {
    importing.value = false
  }
}

onMounted(() => {
  licenseStore.refresh()
})
</script>

<style scoped>
.license-settings__title {
  font-size: 18px;
  font-weight: 600;
  margin: 0 0 6px;
}

.license-settings__desc {
  color: var(--td-text-color-secondary, #666);
  margin: 0 0 20px;
  font-size: 13px;
}

.license-settings__card {
  background: var(--td-bg-color-secondarycontainer, #f6f6f6);
  border-radius: 8px;
  padding: 12px 16px;
  margin-bottom: 24px;
}

.license-settings__row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 6px 0;
  font-size: 14px;
}

.license-settings__label {
  color: var(--td-text-color-secondary, #666);
  flex-shrink: 0;
}

.license-settings__mono {
  font-family: monospace;
  font-size: 12px;
  word-break: break-all;
}

.license-settings__import h4 {
  font-size: 15px;
  font-weight: 600;
  margin: 0 0 6px;
}

.license-settings__hint {
  color: var(--td-text-color-secondary, #666);
  font-size: 13px;
  margin: 0 0 10px;
}

.license-settings__submit {
  margin-top: 12px;
}
</style>
