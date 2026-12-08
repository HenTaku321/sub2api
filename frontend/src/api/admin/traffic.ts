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
export interface TrafficSummary extends TrafficMetadata {
  today_bytes: TrafficBytes
  month_bytes: TrafficBytes
}
export interface TrafficTrend extends TrafficMetadata {
  start_date: string
  end_date: string
  points: { date: string; bytes: TrafficBytes | null }[]
}
export interface TrafficAccount extends TrafficBytes {
  account_id: number
  account_name: string
  deleted: boolean
}
export interface TrafficAccounts extends TrafficMetadata {
  items: TrafficAccount[]
  total: number
  page: number
  page_size: number
}
export interface TrafficQuery {
  start_date?: string
  end_date?: string
  search?: string
  page?: number
  page_size?: number
}

export const trafficAPI = {
  async summary(): Promise<TrafficSummary> {
    return (await apiClient.get<TrafficSummary>('/admin/traffic/summary')).data
  },
  async trend(params: TrafficQuery): Promise<TrafficTrend> {
    return (await apiClient.get<TrafficTrend>('/admin/traffic/trend', { params })).data
  },
  async accounts(params: TrafficQuery): Promise<TrafficAccounts> {
    return (await apiClient.get<TrafficAccounts>('/admin/traffic/accounts', { params })).data
  }
}
