import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getLicenseStatus } from '@/api/license'
import type { LicenseStatus } from '@/api/license/types'

// 授权状态全局 store：锁屏判定与设置页展示共用。
// 后端授权门禁兜底 403（code 3000），此处 fail-closed（探测失败按未授权）。
export const useLicenseStore = defineStore('license', () => {
  const status = ref<LicenseStatus | null>(null)
  const loaded = ref(false)
  let loadingPromise: Promise<void> | null = null

  const ensureLoaded = async (force = false): Promise<void> => {
    if (loaded.value && !force) return
    if (loadingPromise) return loadingPromise

    loadingPromise = (async () => {
      try {
        status.value = await getLicenseStatus()
      } finally {
        loaded.value = true
        loadingPromise = null
      }
    })()

    return loadingPromise
  }

  const locked = computed(
    () => !status.value || !status.value.licensed,
  )

  const refresh = async (): Promise<void> => {
    await ensureLoaded(true)
  }

  return {
    status,
    loaded,
    locked,
    ensureLoaded,
    refresh,
  }
})
