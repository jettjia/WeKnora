import { get, post } from '@/utils/request'
import type { LicenseStatus } from './types'

// getLicenseStatus 获取授权状态（公开端点，锁屏与设置页共用）。
// 失败时 fail-closed：返回 unlicensed，让前端走锁屏（授权门禁后端兜底 403）。
export async function getLicenseStatus(): Promise<LicenseStatus> {
  try {
    const response = await get<{ success: boolean; data: LicenseStatus }>(
      '/api/v1/license/status',
    )
    if (response?.data) return response.data
    return unlicensed()
  } catch {
    return unlicensed()
  }
}

// importLicense 导入授权码（SystemAdmin；未锁死时的续期通道）。
export async function importLicense(
  code: string,
): Promise<LicenseStatus> {
  const response = await post<{ success: boolean; data: LicenseStatus }>(
    '/api/v1/license/import',
    { license: code },
  )
  if (response?.data) return response.data
  throw new Error('授权导入失败：后端未返回状态')
}

function unlicensed(): LicenseStatus {
  return {
    status: 'unlicensed',
    licensed: false,
    customer: '',
    license_id: '',
    days_left: -1,
  }
}
