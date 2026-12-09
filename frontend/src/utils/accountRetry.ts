export const MAX_ACCOUNT_RETRY_INTERVAL_SECONDS = 86400
export const MAX_ACCOUNT_RETRY_COUNT = 10
export const DEFAULT_ACCOUNT_RETRY_CODES = [401, 403, 429]

export interface AccountRetrySettings {
  // null inherits pool mode, preserving existing accounts until explicitly changed.
  enabled: boolean | null
  count: number
  statusCodes: string
  intervalSeconds: number
}

export function loadAccountRetrySettings(credentials: Record<string, unknown> = {}): AccountRetrySettings {
  const count = Number(credentials.pool_mode_retry_count ?? 3)
  const seconds = Number(credentials.same_account_retry_interval_seconds ?? 0)
  return {
    enabled: typeof credentials.same_account_retry_enabled === 'boolean' ? credentials.same_account_retry_enabled : null,
    count: Number.isFinite(count) ? Math.max(0, Math.min(MAX_ACCOUNT_RETRY_COUNT, Math.trunc(count))) : 3,
    statusCodes: Array.isArray(credentials.pool_mode_retry_status_codes) ? credentials.pool_mode_retry_status_codes.join(', ') : '',
    intervalSeconds: Number.isFinite(seconds) ? Math.max(0, Math.min(MAX_ACCOUNT_RETRY_INTERVAL_SECONDS, Math.trunc(seconds))) : 0
  }
}

export function splitRetryInterval(seconds: number) {
  return { hours: Math.floor(seconds / 3600), minutes: Math.floor(seconds % 3600 / 60), seconds: seconds % 60 }
}

export function accountRetryValidationError(settings: AccountRetrySettings, poolMode: boolean): 'invalidCodes' | 'invalidCount' | 'invalidInterval' | null {
  if (!(settings.enabled ?? poolMode)) return null
  if (!Number.isInteger(settings.count) || settings.count < 0 || settings.count > MAX_ACCOUNT_RETRY_COUNT) return 'invalidCount'
  if (!Number.isInteger(settings.intervalSeconds) || settings.intervalSeconds < 0 || settings.intervalSeconds > MAX_ACCOUNT_RETRY_INTERVAL_SECONDS) return 'invalidInterval'
  if (settings.statusCodes.trim() && settings.statusCodes.trim().split(/[,，\s]+/).some(code => !/^\d{3}$/.test(code) || Number(code) < 400 || Number(code) > 599)) return 'invalidCodes'
  return null
}

export function applyAccountRetrySettings(credentials: Record<string, unknown>, settings: AccountRetrySettings, poolMode: boolean): Record<string, unknown> {
  const result = { ...credentials }
  if (settings.enabled !== null) result.same_account_retry_enabled = settings.enabled
  else delete result.same_account_retry_enabled
  if ((settings.enabled ?? poolMode) || settings.enabled === false) {
    result.pool_mode_retry_count = settings.count
    if (settings.statusCodes.trim()) {
      result.pool_mode_retry_status_codes = [...new Set(settings.statusCodes.trim().split(/[,，\s]+/).map(Number))].sort((a, b) => a - b)
    } else if (!Array.isArray(credentials.pool_mode_retry_status_codes) || credentials.pool_mode_retry_status_codes.length !== 0) {
      delete result.pool_mode_retry_status_codes
    }
    if (settings.intervalSeconds > 0) result.same_account_retry_interval_seconds = settings.intervalSeconds
    else delete result.same_account_retry_interval_seconds
  }
  return result
}
