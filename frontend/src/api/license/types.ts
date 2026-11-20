// LicenseStatus 对应后端 GET /api/v1/license/status 的 data 载荷
// （internal/types.LicenseStatus）。
export interface LicenseStatus {
  status:
    | 'active'
    | 'unlicensed'
    | 'expired'
    | 'not_yet_valid'
    | 'machine_mismatch'
    | 'clock_rollback'
    | 'machine_unknown'
    | 'invalid'
  licensed: boolean
  customer?: string
  license_id?: string
  expires_at?: string
  days_left: number
}

export const LICENSE_REQUIRED_ERROR_CODE = 3000
