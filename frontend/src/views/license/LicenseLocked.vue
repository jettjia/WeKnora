<template>
  <div class="license-locked">
    <div class="license-locked__card">
      <div class="license-locked__icon">🔒</div>
      <h1 class="license-locked__title">{{ $t('license.title') }}</h1>
      <p class="license-locked__subtitle">{{ $t('license.subtitle') }}</p>

      <div class="license-locked__status">
        <div class="license-locked__row">
          <span class="license-locked__label">{{ $t('license.statusLabel') }}</span>
          <t-tag :theme="statusTagTheme" variant="light-outline">{{ statusText }}</t-tag>
        </div>
        <div v-if="status?.customer" class="license-locked__row">
          <span class="license-locked__label">{{ $t('license.customerLabel') }}</span>
          <span>{{ status.customer }}</span>
        </div>
        <div v-if="status?.expires_at" class="license-locked__row">
          <span class="license-locked__label">{{ $t('license.expiresLabel') }}</span>
          <span>{{ expiresText }}</span>
        </div>
      </div>

      <div class="license-locked__howto">
        <h2>{{ $t('license.howToTitle') }}</h2>
        <ol>
          <li>{{ $t('license.step1') }}</li>
          <li>{{ $t('license.step2') }}</li>
          <li>{{ $t('license.step3') }}</li>
        </ol>
      </div>

      <t-button theme="primary" :loading="refreshing" @click="onRefresh">
        {{ $t('license.retry') }}
      </t-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useLicenseStore } from '@/stores/license'

const { t } = useI18n()
const licenseStore = useLicenseStore()
const router = useRouter()
const refreshing = ref(false)

const status = computed(() => licenseStore.status)

const statusText = computed(() => {
  switch (status.value?.status) {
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
    case 'invalid':
      return t('license.statusInvalid')
    default:
      return t('license.statusUnlicensed')
  }
})

const statusTagTheme = computed<'danger' | 'warning'>(() => {
  switch (status.value?.status) {
    case 'expired':
    case 'machine_mismatch':
    case 'clock_rollback':
    case 'machine_unknown':
    case 'invalid':
      return 'danger'
    default:
      return 'warning'
  }
})

const expiresText = computed(() => {
  if (!status.value?.expires_at) return ''
  const date = new Date(status.value.expires_at)
  return `${date.toLocaleString()}（${t('license.daysLeft')}: ${status.value.days_left}）`
})

async function onRefresh(): Promise<void> {
  refreshing.value = true
  try {
    await licenseStore.refresh()
    if (!licenseStore.locked) {
      MessagePlugin.success(t('license.activated'))
      router.push('/login')
    }
  } finally {
    refreshing.value = false
  }
}

onMounted(() => {
  licenseStore.ensureLoaded()
})
</script>

<style scoped>
.license-locked {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--td-bg-color-page, #f3f3f3);
  padding: 24px;
}

.license-locked__card {
  max-width: 520px;
  width: 100%;
  background: var(--td-bg-color-container, #fff);
  border-radius: 12px;
  padding: 40px 36px;
  box-shadow: var(--td-shadow-1, 0 2px 8px rgba(0, 0, 0, 0.08));
  text-align: center;
}

.license-locked__icon {
  font-size: 44px;
  margin-bottom: 8px;
}

.license-locked__title {
  font-size: 22px;
  font-weight: 600;
  margin: 0 0 6px;
}

.license-locked__subtitle {
  color: var(--td-text-color-secondary, #666);
  margin: 0 0 20px;
}

.license-locked__status {
  text-align: left;
  background: var(--td-bg-color-secondarycontainer, #f6f6f6);
  border-radius: 8px;
  padding: 12px 16px;
  margin-bottom: 20px;
}

.license-locked__row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 4px 0;
  font-size: 14px;
}

.license-locked__label {
  color: var(--td-text-color-secondary, #666);
  flex-shrink: 0;
}

.license-locked__howto {
  text-align: left;
  margin-bottom: 24px;
}

.license-locked__howto h2 {
  font-size: 15px;
  font-weight: 600;
  margin: 0 0 8px;
}

.license-locked__howto ol {
  margin: 0;
  padding-left: 20px;
  color: var(--td-text-color-secondary, #555);
  font-size: 13px;
  line-height: 1.9;
}

.license-locked__howto code {
  background: var(--td-bg-color-secondarycontainer, #f0f0f0);
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 12px;
}
</style>
