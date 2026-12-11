import { apiClient } from '../client'

export interface TrafficBytes {
  client_received_bytes: number
  client_sent_bytes: number
  upstream_received_bytes: number
  upstream_sent_bytes: number
}
export interface TrafficMetadata {
  started_at: string
  updated_at: string | null
  timezone: string
  stale: boolean
  today: string
}
export interface AccountTraffic {
  today_bytes: TrafficBytes
  month_bytes: TrafficBytes
  stale: boolean
}
export interface AccountTrafficBatch extends TrafficMetadata {
  accounts: Record<string, AccountTraffic>
}
export interface TrafficSummary extends TrafficMetadata {
  total_bytes: TrafficBytes
  today_bytes: TrafficBytes
  month_bytes: TrafficBytes
}
export const trafficAPI = {
  async summary(signal?: AbortSignal): Promise<TrafficSummary> {
    return (await apiClient.get<TrafficSummary>('/admin/traffic/summary', { signal })).data
  },
  async accounts(account_ids: number[], signal?: AbortSignal): Promise<AccountTrafficBatch> {
    return (await apiClient.post<AccountTrafficBatch>('/admin/accounts/traffic/batch', { account_ids }, { signal })).data
  }
}
