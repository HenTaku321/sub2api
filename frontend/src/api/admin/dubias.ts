import { apiClient } from '../client'
import type { BasePaginationResponse, FetchOptions } from '@/types'

export interface TestDiagnostic {
  stage: string
  sample?: number
  completed: number
  http_status?: number
  code?: string
  error_type?: string
  message?: string
  request_id?: string
  retry_after?: string
  reset?: string
  elapsed_ms: number
}
export interface FingerprintSample {
  sample: number
  input_tokens: number | null
  cached_tokens: number | null
  candidate?: string
  family?: string
  error?: string
  diagnostic?: TestDiagnostic
  parsed?: number
  expected?: number
  elapsed_ms?: number
}
export interface FingerprintResult {
  decision: string
  family: string
  built_at: string
  used_outputs: number
  results: { display_name: string; probability: number | null }[]
}
export interface DubiasCursor {
  plans: number
  references: number
  template?: number
}
export interface DubiasContext {
  source: 'sampled' | 'fallback'
  fill_tokens?: number
  reason?: string
}
export interface DubiasStatus {
  codex_template?: {
    captured_at: string
    messages: number
    input_tokens?: number
    fill_tokens: number
  } | null
  codex_template_reason?: string
  timezone: string
  codex_version: string
  codex_source: string
  references: {
    built_at: string
    embedded_at: string
    model_count: number
    source: string
    checking: boolean
    checked_at?: string
    next_check_at?: string
    error?: string
    cache_warning?: boolean
  }
}
export interface DubiasRun {
  codex_context?: DubiasContext
  status: string
  started_at: string
  elapsed_ms: number
  diagnostic?: TestDiagnostic
  error?: string
  samples: FingerprintSample[]
  ranking?: FingerprintResult
  previous?: {display_name: string; family: string; built_at: string}
  model_changed?: boolean
  family_changed?: boolean
  bank_changed?: boolean
}
export interface DubiasOptions {
  cron_expression: string
  max_results: number
  use_codex: boolean
  fingerprint_warmup: boolean
  fingerprint_concurrent: boolean
  enabled: boolean
}
export interface DubiasNotificationOptions {
  enabled: boolean
  chat_id: string
  include_manual: boolean
  events: {
    success: boolean
    failure: boolean
    incomplete: boolean
    model_changed: boolean
    family_changed: boolean
    bank_changed: boolean
  }
}
export interface DubiasNotificationSettings extends DubiasNotificationOptions {
  bot_token_configured: boolean
  encryption_key_configured: boolean
}
export interface DubiasNotificationUpdate extends DubiasNotificationOptions {
  bot_token?: string
  clear_bot_token?: boolean
}
export interface DubiasPlan extends DubiasOptions {
  id: number
  account_id: number
  account_name: string
  model_id: string
  queued: boolean
  running: boolean
  next_run_at: string
  latest?: DubiasRun
  last_scored?: { display_name: string }
}
const base = '/admin/dubias'
const plans = base + '/plans'
const notifications = base + '/notifications'
export const dubiasAPI = {
  notifications: async () => (await apiClient.get<DubiasNotificationSettings>(notifications)).data,
  saveNotifications: (settings: DubiasNotificationUpdate) => apiClient.put(notifications, settings),
  testNotifications: (target: Pick<DubiasNotificationUpdate, 'chat_id' | 'bot_token'>) =>
    apiClient.post(notifications + '/test', target),
  changes: async (cursor: DubiasCursor | undefined, signal: AbortSignal) => {
    const { data } = await apiClient.get<DubiasCursor>(base + '/changes', {
      params: { ...cursor }, signal, timeout: cursor ? 30000 : 5000
    })
    // An older deployment or proxy can return an HTML fallback instead of a cursor.
    if (!Number.isSafeInteger(data?.plans) || !Number.isSafeInteger(data?.references)) {
      throw new Error('Invalid Dubias change cursor')
    }
    return data
  },
  status: async () => (await apiClient.get<DubiasStatus>(base + '/status')).data,
  refresh: async () => (await apiClient.post<DubiasStatus>(base + '/refresh')).data,
  list: async (page: number, page_size: number, search: string, opts?: FetchOptions) =>
    (await apiClient.get<BasePaginationResponse<DubiasPlan>>(plans, { ...opts, params: { page, page_size, search } })).data,
  history: async (id: number, page: number) =>
    (await apiClient.get<BasePaginationResponse<DubiasRun>>(`${plans}/${id}/results`, { params: { page, page_size: 10 } })).data,
  create: (account_ids: number[], model_id: string, options: DubiasOptions) => apiClient.post(plans, { account_ids, model_id, ...options }),
  update: (id: number, options: DubiasOptions) => apiClient.put(`${plans}/${id}`, options),
  run: (id: number) => apiClient.post(`${plans}/${id}/run`),
  delete: (id: number) => apiClient.delete(`${plans}/${id}`)
}
