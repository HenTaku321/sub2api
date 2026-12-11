import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import UsageStatsCards from '../UsageStatsCards.vue'
import type { UsageStatsResponse } from '@/types'

const messages: Record<string, string> = {
  'usage.totalRequests': 'Total Requests',
  'usage.totalTokens': 'Total Tokens',
  'usage.in': 'In',
  'usage.out': 'Out',
  'usage.cacheTotal': 'Cache',
  'usage.cacheBreakdown': 'Cache Token Breakdown',
  'usage.cacheCreationTokensLabel': 'Cache Creation',
  'usage.cacheReadTokensLabel': 'Cache Read',
  'usage.totalCost': 'Total Cost',
  'usage.accountCost': 'Cost',
  'usage.standardCost': 'Standard',
  'usage.avgDuration': 'Avg Duration',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

const stats = {
  total_requests: 1,
  total_input_tokens: 100,
  total_output_tokens: 50,
  total_cache_tokens: 34,
  total_cache_creation_tokens: 12,
  total_cache_read_tokens: 22,
  total_tokens: 184,
  total_cost: 0.001,
  total_actual_cost: 0.001,
  total_account_cost: 0.001,
  average_duration_ms: 250,
}

describe('UsageStatsCards', () => {
  it('updates traffic with selected-range statistics without a range caption for both roles', async () => {
    for (const showAccountCost of [true, false]) {
      const wrapper = mount(UsageStatsCards, { props: {
        stats: { ...stats, client_received_bytes: 1000, client_sent_bytes: 2000 }, showAccountCost
      } })
      const card = () => wrapper.get('[data-testid="traffic-stats-card"]')
      expect(wrapper.text()).not.toContain('in selected range')
      expect(wrapper.text()).not.toContain('usage.inSelectedRange')
      expect(card().text()).toContain('1.00 KB')
      await wrapper.setProps({ stats: { ...stats, client_received_bytes: 3000, client_sent_bytes: 4000 } })
      expect(card().text()).toContain('3.00 KB')
      expect(card().text()).toContain('4.00 KB')
      expect(card().text()).not.toContain('1.00 KB')
      expect(card().text()).not.toContain('traffic.totalTraffic')
      wrapper.unmount()
    }
  })

  it('shows cache token breakdown values', () => {
    const wrapper = mount(UsageStatsCards, {
      props: {
        stats,
      },
      global: {
        stubs: {
          Icon: true,
          Teleport: true,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('Cache: 34')
    expect(text).toContain('Cache Token Breakdown')
    expect(text).toContain('Cache Creation')
    expect(text).toContain('12')
    expect(text).toContain('Cache Read')
    expect(text).toContain('22')
  })

  it('keeps the cache tooltip out of the layout while it is hidden', () => {
    const wrapper = mount(UsageStatsCards, {
      props: {
        stats,
      },
      global: {
        stubs: {
          Icon: true,
          Teleport: true,
        },
      },
    })

    // 浮层挂到 body 且默认 display: none，固定宽度不会撑宽窄屏页面
    const tooltip = wrapper.get('[role="tooltip"]')
    expect(tooltip.isVisible()).toBe(false)
  })
})

describe('UsageStatsCards', () => {
  it('shows client traffic and the server-supplied recent RPM/TPM for both roles', () => {
    const stats = { total_requests: 99999, rpm: 12, tpm: 2400, client_received_bytes: 1200, client_sent_bytes: 3400, upstream_sent_bytes: 9000, upstream_received_bytes: 8000 } as UsageStatsResponse
    for (const showAccountCost of [true, false]) {
      const wrapper = mount(UsageStatsCards, { props: { stats, showAccountCost } })
      const traffic = wrapper.get('[data-testid="traffic-stats-card"]')
      expect(traffic.text()).toContain('1.20 KB')
      expect(traffic.text()).toContain('3.40 KB')
      expect(traffic.text()).not.toContain('9.00 KB')
      const performance = wrapper.get('[data-testid="performance-stats-card"]')
      expect(performance.text()).toContain('12')
      expect(performance.text()).toContain('2.40K')
      expect(performance.text()).toContain('RPM')
      expect(performance.text()).toContain('TPM')
      expect(performance.text()).toContain('traffic.recentRate')
      wrapper.unmount()
    }
  })
  it('shows unknown traffic before the stats arrive, and accepts measured zero', async () => {
    const wrapper = mount(UsageStatsCards, { props: { stats: null } })
    expect(wrapper.get('[data-testid="traffic-stats-card"]').text()).toContain('—')
    await wrapper.setProps({ stats: { client_received_bytes: 0, client_sent_bytes: 0 } as UsageStatsResponse })
    expect(wrapper.get('[data-testid="traffic-stats-card"]').text()).toContain('0 B')
  })
})
