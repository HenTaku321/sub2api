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
        <div v-for="row in data" :key="row.id" :data-account-id="row.id"><slot name="cell-traffic" :row="row" /></div>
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
        AccountTableActions: {
          emits: ['refresh'],
          template: `<div><button data-test="manual-refresh" @click="$emit('refresh')" /><slot name="after" /></div>`
        },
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
  ...metadata, accounts: { '7': { today_bytes: bytes, month_bytes: bytes, stale: false } }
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
    expect(wrapper.get('[data-column="traffic"]').text()).toBe('sortable')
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

  it('shows recorded traffic without completeness notices even when marked stale', async () => {
    const zero = { ...bytes, upstream_received_bytes: 0, upstream_sent_bytes: 0 }
    batchTraffic.mockResolvedValueOnce({
      ...metadata,
      stale: true,
      accounts: {
        '7': { today_bytes: bytes, month_bytes: bytes, stale: true },
        '8': { today_bytes: zero, month_bytes: zero, stale: false }
      }
    })
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-account-id="7"]').text()).toContain('1.23 KB')
    expect(wrapper.get('[data-account-id="7"]').text()).toContain('5.68 KB')
    expect(wrapper.get('[data-account-id="8"]').text()).toContain('0 B')
    expect(wrapper.text()).not.toContain('traffic.staleShort')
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
    batchTraffic.mockResolvedValueOnce({ ...metadata, accounts: { '9': { today_bytes: nextBytes, month_bytes: nextBytes, stale: false } } })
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
    batchTraffic.mockResolvedValueOnce({ ...metadata, accounts: { '9': { today_bytes: nextBytes, month_bytes: nextBytes, stale: false } } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(batchTraffic).toHaveBeenCalledTimes(2)
    expect(batchTraffic).toHaveBeenLastCalledWith([9], expect.any(AbortSignal))
    expect((batchTraffic.mock.calls[1][1] as AbortSignal).aborted).toBe(false)
    expect(wrapper.text()).toContain('4.57 KB')
  })
})


describe('account capacity refresh', () => {
  it('updates RPM when all accounts stay idle, including a reset to zero', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] })
    localStorage.setItem('account-table-sort', JSON.stringify({ key: 'capacity', order: 'desc' }))
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const idle = (index: number, rpm: number) => ({ ...rows[index], current_concurrency: 0, base_rpm: 20, current_rpm: rpm })
    listAccounts.mockResolvedValueOnce({ items: [idle(0, 5), idle(1, 2)], total: 2, pages: 1 })
    listWithEtag.mockResolvedValueOnce({
      etag: 'rpm', notModified: false,
      data: { items: [idle(1, 3), idle(0, 0)], total: 2, pages: 1 }
    })
    wrapper = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('data')).toMatchObject([
      { id: 8, current_rpm: 3 }, { id: 7, current_rpm: 0 }
    ])
  })

  it.each([200, 304])('ignores a late %i and its ETag after a manual refresh', async (status) => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] })
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const page = (count: number) => ({ items: [{ ...rows[0], current_concurrency: count }], total: 1, pages: 1 })
    listAccounts.mockResolvedValueOnce(page(1)).mockResolvedValueOnce(page(3))
    let finish!: (response: unknown) => void
    listWithEtag
      .mockResolvedValueOnce({ notModified: false, etag: 'old', data: page(2) })
      .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ notModified: false, etag: 'fresh', data: page(0) })
    wrapper = mountView()
    await flushPromises()
    const concurrency = () => wrapper.getComponent(DataTableStub).props('data')[0].current_concurrency
    await vi.advanceTimersByTimeAsync(12000)
    expect(concurrency()).toBe(2)
    const { etag, signal } = listWithEtag.mock.calls[1][3]
    expect(etag).toBe('old')

    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(signal.aborted).toBe(true)
    expect(concurrency()).toBe(3)
    // Simulate a response already queued before the HTTP cancellation took effect.
    finish(status === 304
      ? { notModified: true, etag: 'old', data: null }
      : { notModified: false, etag: 'late', data: page(1) })
    await flushPromises()
    expect(concurrency()).toBe(3)
    expect(batchTraffic).toHaveBeenCalledTimes(3)

    await vi.advanceTimersByTimeAsync(6000)
    expect(listWithEtag.mock.calls[2][3].etag).toBeNull()
    expect(concurrency()).toBe(0)
  })

  it('keeps the new page when an old automatic refresh finishes late', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] })
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    let finish!: (response: unknown) => void
    listWithEtag.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    wrapper = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(6000)
    listAccounts.mockResolvedValueOnce({ items: [{ ...rows[0], id: 9 }], total: 4, pages: 2 })
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    finish({ notModified: false, etag: 'page-one', data: { items: rows, total: 4, pages: 2 } })
    await flushPromises()
    expect(wrapper.findAll('[data-account-id]').map(row => row.attributes('data-account-id'))).toEqual(['9'])
    expect(batchTraffic).toHaveBeenLastCalledWith([9], expect.any(AbortSignal))
  })
})

describe('account traffic and active capacity sorting', () => {
  it.each(['traffic', 'capacity'])('sorts %s on the server, resets the page, and keeps filters', async (key) => {
    localStorage.setItem('account-filter-values', JSON.stringify({ platform: 'openai', status: 'active', search: 'saved-search' }))
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get(`[data-column="${key}"]`).text()).toBe('sortable')
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[0]).toBe(2)

    for (const order of ['desc', 'asc']) {
      wrapper.findComponent(DataTableStub).vm.$emit('sort', key, order)
      await flushPromises()
      expect(listAccounts).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({
        platform: 'openai', status: 'active', search: 'saved-search', sort_by: key, sort_order: order
      }), expect.anything())
    }
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listAccounts).toHaveBeenLastCalledWith(2, 20, expect.objectContaining({ sort_by: key, sort_order: 'asc' }), expect.anything())
  })

  it.each(['traffic', 'capacity'])('restores the saved %s sort after reopening the page', async (key) => {
    localStorage.setItem('account-table-sort', JSON.stringify({ key, order: 'desc' }))
    wrapper = mountView()
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledWith(1, 20, expect.objectContaining({ sort_by: key, sort_order: 'desc' }), expect.anything())
  })

  it.each(['traffic', 'capacity'])('keeps %s ordering during automatic refresh', async (key) => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout', 'Date'] })
    localStorage.setItem('account-table-sort', JSON.stringify({ key, order: 'desc' }))
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    wrapper = mountView()
    await flushPromises()
    listWithEtag.mockResolvedValueOnce({
      etag: 'reordered', notModified: false,
      data: { items: [rows[1], rows[0]], total: 4, pages: 2 }
    })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(listWithEtag).toHaveBeenCalledWith(1, 20, expect.objectContaining({ sort_by: key, sort_order: 'desc' }), expect.anything())
    expect(wrapper.findAll('[data-account-id]').map(row => row.attributes('data-account-id'))).toEqual(['8', '7'])
  })
})
