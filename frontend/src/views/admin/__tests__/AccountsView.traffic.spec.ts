import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import AccountsView from '../AccountsView.vue'
import type { AccountTrafficBatch } from '@/api/admin/traffic'

const { listAccounts, listWithEtag, batchTraffic } = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  batchTraffic: vi.fn()
}))

vi.mock('@/api/admin/traffic', () => ({ trafficAPI: { accounts: batchTraffic } }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      list: listAccounts,
      listWithEtag,
      getBatchTodayStats: vi.fn().mockResolvedValue({ stats: {} }),
      getUpstreamBillingProbeSettings: vi.fn().mockResolvedValue({ enabled: true, interval_minutes: 30 }),
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      toggleSchedulable: vi.fn()
    },
    proxies: { getAllWithCount: vi.fn().mockResolvedValue([]) },
    groups: { getAll: vi.fn().mockResolvedValue([]) }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn(), showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', isSimpleMode: false })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})

const DataTableStub = {
  props: ['columns', 'data'],
  emits: ['sort'],
  template: `
    <div data-test="data-table">
      <span v-for="column in columns" :key="column.key" :data-column="column.key">
        {{ column.sortable ? 'sortable' : 'fixed' }}
      </span>
      <template v-if="columns.some(column => column.key === 'traffic')">
        <div v-for="row in data" :key="row.id"><slot name="cell-traffic" :row="row" /></div>
      </template>
      <button data-test="sort-priority" @click="$emit('sort', 'priority', 'desc')" />
    </div>
  `
}

function mountView() {
  return mount(AccountsView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: {
          template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
        },
        DataTable: DataTableStub,
        AccountTableActions: { template: '<div><slot name="after" /></div>' },
        AccountTableFilters: true,
        AccountBulkActionsBar: true,
        Pagination: {
          emits: ['update:page'],
          template: `<button data-test="next-page" @click="$emit('update:page', 2)" />`
        },
        ConfirmDialog: true,
        AccountActionMenu: true,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: true,
        AccountStatsModal: true,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: true,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: true,
        AccountStatusIndicator: true,
        AccountTodayStatsCell: true,
        AccountGroupsCell: true,
        AccountUsageCell: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: true
      }
    }
  })
}


const bytes = {
  client_received_bytes: 0,
  client_sent_bytes: 0,
  upstream_received_bytes: 1234,
  upstream_sent_bytes: 5678
}
const metadata = {
  started_at: '2026-12-08T01:00:00Z', updated_at: '2026-12-08T02:00:00Z',
  timezone: 'UTC', today: '2026-12-08', stale: false
}
const rows = [7, 8].map(id => ({
  id, name: `account-${id}`, platform: 'openai', type: 'apikey',
  credentials: {}, extra: {}, account_groups: []
}))
const firstBatch = {
  ...metadata, accounts: { '7': { today_bytes: bytes, month_bytes: bytes } }
}
let wrapper: ReturnType<typeof mountView>

beforeEach(() => {
  localStorage.clear()
  listAccounts.mockReset().mockResolvedValue({ items: rows, total: 4, pages: 2, page: 1, page_size: 20 })
  listWithEtag.mockReset()
  batchTraffic.mockReset().mockResolvedValue(firstBatch)
})
afterEach(() => {
  wrapper?.unmount()
  vi.useRealTimers()
})

describe('account traffic column', () => {
  it('fetches visible accounts in one batch and displays both periods', async () => {
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-column="traffic"]').text()).toBe('fixed')
    expect(batchTraffic).toHaveBeenCalledTimes(1)
    expect(batchTraffic).toHaveBeenCalledWith([7, 8], expect.any(AbortSignal))
    expect(wrapper.text()).toContain('1.23 KB')
    expect(wrapper.text()).toContain('5.68 KB')
    expect(wrapper.text()).toContain('traffic.today')
    expect(wrapper.text()).toContain('traffic.month')
  })

  it('does not query when the column is hidden', async () => {
    localStorage.setItem('account-hidden-columns', JSON.stringify(['traffic']))
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-column="traffic"]').exists()).toBe(false)
    expect(batchTraffic).not.toHaveBeenCalled()
  })

  it('shows failures instead of invented zero traffic', async () => {
    batchTraffic.mockRejectedValueOnce(new Error('offline'))
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('traffic.loadError')
    expect(wrapper.text()).not.toContain('0 B')
  })

  it('aborts its pending request on unmount', async () => {
    batchTraffic.mockImplementationOnce(() => new Promise(() => {}))
    wrapper = mountView()
    await flushPromises()
    const signal = batchTraffic.mock.calls[0][1] as AbortSignal
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
  })

  it('loads the new page and ignores a late response for the previous page', async () => {
    let resolveFirst!: (data: AccountTrafficBatch) => void
    batchTraffic.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    wrapper = mountView()
    await flushPromises()
    const firstSignal = batchTraffic.mock.calls[0][1] as AbortSignal
    listAccounts.mockResolvedValueOnce({ items: [{ ...rows[0], id: 9 }], total: 4, pages: 2, page: 2, page_size: 20 })
    const nextBytes = { ...bytes, upstream_received_bytes: 9876 }
    batchTraffic.mockResolvedValueOnce({ ...metadata, accounts: { '9': { today_bytes: nextBytes, month_bytes: nextBytes } } })
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(batchTraffic).toHaveBeenLastCalledWith([9], expect.any(AbortSignal))
    expect(firstSignal.aborted).toBe(true)
    expect(wrapper.text()).toContain('9.88 KB')
    resolveFirst(firstBatch)
    await flushPromises()
    expect(wrapper.text()).toContain('9.88 KB')
    expect(wrapper.text()).not.toContain('1.23 KB')
  })

  it('keeps the fresh traffic query alive when an automatic refresh replaces rows', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] })
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    wrapper = mountView()
    await flushPromises()
    const nextBytes = { ...bytes, upstream_received_bytes: 4567 }
    listWithEtag.mockResolvedValueOnce({
      etag: 'updated', notModified: false,
      data: { items: [{ ...rows[0], id: 9 }], total: 1, pages: 1 }
    })
    batchTraffic.mockResolvedValueOnce({ ...metadata, accounts: { '9': { today_bytes: nextBytes, month_bytes: nextBytes } } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(batchTraffic).toHaveBeenCalledTimes(2)
    expect(batchTraffic).toHaveBeenLastCalledWith([9], expect.any(AbortSignal))
    expect((batchTraffic.mock.calls[1][1] as AbortSignal).aborted).toBe(false)
    expect(wrapper.text()).toContain('4.57 KB')
  })
})
