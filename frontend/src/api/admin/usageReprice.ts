import { apiClient } from '../client'
import type { AdminGroup } from '@/types'

export interface RepriceFilter {
  group_id: number
  models: string[]
  start: string
  end: string
  model?: string
  user_id?: number
  account_id?: number
  billing_type?: number
}
export interface RepriceItem {
  id: number
  user_id: number
  key_id: number
  account_id: number
  subscription_id?: number
  billing_type: number
  balance: number
  created_at: string
  tokens: number
  model: string
  requested: string
  upstream: string
  original: number
  cost: { ActualCost: number; TotalCost: number }
  account_cost: number
  account_quota: number
  effects: string[] | null
  category: 'eligible' | 'review' | 'skipped'
  reason?: string
  status?: string
}
export interface RepriceTask {
  id: number
  actor_id: number
  created_at: string
  expires_at: string
  filters: RepriceFilter
  total: number
  applied: number
  skipped: number
  amount: number
  status: string
  error_code?: string
  refresh_pending: boolean
  items?: RepriceItem[]
}

// Compare effective prices per alias. Adding a name to a card does not change
// prices for all its existing aliases. Exclude database IDs and display order.
export function changedTokenModels(before: AdminGroup, after: AdminGroup): string[] {
  function prices(group: AdminGroup) {
    const result = new Map<string, string>()
    for (const card of group.model_pricing ?? []) {
      if (card.billing_mode && card.billing_mode !== 'token') continue
      const signature = JSON.stringify([
        !!group.long_context_pricing_enabled,
        card.input_price,
        card.output_price,
        card.fast_multiplier,
        card.flex_multiplier,
        card.ultrafast_multiplier,
        card.cache_read_price,
        card.cache_write_price,
        card.cache_write_1h_price,
        card.cache_write_12h_price,
        Object.entries(card.reasoning_effort_multipliers ?? {}).sort(),
      ])
      for (const model of card.models) result.set(model.trim().toLowerCase(), signature)
    }
    return result
  }
  const old = prices(before)
  return [...prices(after)].filter(([name, price]) => old.get(name) !== price).map(([name]) => name)
}

export function dateRange(group_id: number, models: string[], now = new Date()): RepriceFilter {
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 6)
  const end = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1)
  return { group_id, models, start: start.toISOString(), end: end.toISOString() }
}

const path = '/admin/usage/reprice'
export const usageReprice = {
  async summary(filter: RepriceFilter) {
    return (await apiClient.post<RepriceTask>(path + '/summary', filter)).data
  },
  async preview(filter: RepriceFilter) {
    return (await apiClient.post<RepriceTask>(path + '/preview', filter)).data
  },
  async confirm(preview_id: number, ids: number[]) {
    return (
      await apiClient.post<RepriceTask>(
        path + '/tasks',
        { preview_id, ids },
        { headers: { 'Idempotency-Key': 'reprice-confirm-' + preview_id } },
      )
    ).data
  },
  async list(group_id: number) {
    return (await apiClient.get<RepriceTask[]>(path + '/tasks', { params: { group_id } })).data
  },
  async task(id: number) {
    return (await apiClient.get<RepriceTask>(path + '/tasks/' + id)).data
  },
  async cancel(id: number) {
    return (
      await apiClient.post<RepriceTask>(
        path + '/tasks/' + id + '/cancel',
        {},
        { headers: { 'Idempotency-Key': 'reprice-cancel-' + id } },
      )
    ).data
  },
}
