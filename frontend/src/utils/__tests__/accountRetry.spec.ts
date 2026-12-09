import { describe, expect, it } from 'vitest'
import { accountRetryValidationError, applyAccountRetrySettings, loadAccountRetrySettings, splitRetryInterval } from '../accountRetry'

describe('account retry credentials', () => {
  it('preserves legacy inheritance and unknown credentials on an unrelated edit', () => {
    const credentials = { pool_mode: true, pool_mode_retry_count: 2, api_key: 'unchanged' }
    const settings = loadAccountRetrySettings(credentials)
    expect(settings.enabled).toBeNull()
    expect(applyAccountRetrySettings(credentials, settings, true)).toEqual(credentials)
  })
  it('saves one OAuth retry budget with a duration expressed in seconds', () => {
    const settings = { enabled: true, count: 4, statusCodes: '503，429,503', intervalSeconds: 3723 }
    expect(splitRetryInterval(settings.intervalSeconds)).toEqual({ hours: 1, minutes: 2, seconds: 3 })
    const saved = applyAccountRetrySettings({}, settings, false)
    expect(saved).toEqual({ same_account_retry_enabled: true, pool_mode_retry_count: 4, pool_mode_retry_status_codes: [429, 503], same_account_retry_interval_seconds: 3723 })
    expect(loadAccountRetrySettings(saved)).toEqual({ ...settings, statusCodes: '429, 503' })
    expect(saved).not.toHaveProperty('pool_mode')
  })
  it('retains settings when disabled and preserves explicit empty code lists', () => {
    const credentials = { pool_mode: true, pool_mode_retry_status_codes: [], same_account_retry_interval_seconds: 600 }
    const settings = { ...loadAccountRetrySettings(credentials), enabled: false }
    expect(applyAccountRetrySettings(credentials, settings, true)).toMatchObject({
      same_account_retry_enabled: false, pool_mode: true, pool_mode_retry_status_codes: [], same_account_retry_interval_seconds: 600
    })
  })
  it('rejects invalid counts, codes and durations, but allows zero retries and the maximum duration', () => {
    const settings = { enabled: true, count: 0, statusCodes: '429, 503', intervalSeconds: 86400 }
    expect(accountRetryValidationError(settings, false)).toBeNull()
    expect(accountRetryValidationError({ ...settings, count: 11 }, false)).toBe('invalidCount')
    expect(accountRetryValidationError({ ...settings, statusCodes: '200,429' }, false)).toBe('invalidCodes')
    for (const value of [-1, 86401, 0.5, NaN, Infinity]) {
      expect(accountRetryValidationError({ ...settings, intervalSeconds: value }, false)).toBe('invalidInterval')
    }
  })
})
