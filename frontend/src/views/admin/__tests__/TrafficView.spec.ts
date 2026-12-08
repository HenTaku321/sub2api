import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import TrafficView from '../TrafficView.vue'
import { formatTrafficBytes } from '@/utils/traffic'

const api = vi.hoisted(() => ({ summary: vi.fn(), trend: vi.fn(), accounts: vi.fn() }))
vi.mock('@/api/admin/traffic', () => ({ trafficAPI: api }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('vue-chartjs', () => ({ Line: { name: 'Line', props: ['data', 'options'], template: '<div />' } }))
vi.mock('vue-i18n', async (importOriginal) => ({ ...(await importOriginal<typeof import('vue-i18n')>()), useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } }) }))

const bytes = { client_received_bytes: 1000, client_sent_bytes: 2000, upstream_received_bytes: 3000, upstream_sent_bytes: 4000 }
const metadata = { started_at: '2026-12-08T08:00:00Z', updated_at: '2026-12-08T09:00:00Z', timezone: 'UTC', today: '2026-12-08', stale: false }
const wrappers: VueWrapper[] = []
async function render() {
  const wrapper = mount(TrafficView, { global: { stubs: { AppLayout: { template: '<main><slot /></main>' }, LoadingSpinner: true } } })
  wrappers.push(wrapper)
  await flushPromises()
  return wrapper
}
beforeEach(() => {
  vi.useFakeTimers()
  api.summary.mockReset().mockResolvedValue({ ...metadata, today_bytes: bytes, month_bytes: bytes })
  api.trend.mockReset().mockResolvedValue({ ...metadata, start_date: '2026-11-09', end_date: '2026-12-08', points: [
    { date: '2026-12-07', bytes: null }, { date: '2026-12-08', bytes }
  ] })
  api.accounts.mockReset().mockResolvedValue({ ...metadata, items: [{ ...bytes, account_id: 7, account_name: 'Example', deleted: true }], total: 21, page: 1, page_size: 20 })
})
afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()); vi.useRealTimers() })

describe('TrafficView', () => {
  it('shows both directions, deleted accounts and missing history as gaps', async () => {
    const wrapper = await render()
    expect(wrapper.text()).toContain('3.00 KB')
    expect(wrapper.text()).toContain('7.00 KB')
    expect(wrapper.text()).toContain('Example')
    expect(wrapper.text()).toContain('traffic.deleted')
    expect(wrapper.text()).toContain('traffic.historyNotice')
    const data = wrapper.findComponent({ name: 'Line' }).props('data')
    expect(data.datasets[0].data).toEqual([null, 1000])
    expect(data.datasets[2].data).toEqual([null, 3000])
  })
  it('applies dates and resets pagination when searching accounts', async () => {
    const wrapper = await render()
    await wrapper.find('[data-testid="start-date"]').setValue('2026-12-01')
    await wrapper.find('[data-testid="end-date"]').setValue('2026-12-08')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.accounts).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-12-01', end_date: '2026-12-08' }))
    const next = wrapper.findAll('button').find(button => button.text() === 'traffic.next')!
    await next.trigger('click'); await flushPromises()
    expect(api.accounts).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2 }))
    await wrapper.find('[data-testid="account-search"]').setValue('  Example ')
    await vi.advanceTimersByTimeAsync(310); await flushPromises()
    expect(api.accounts).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'Example', page: 1 }))
  })
  it('returns to an available page when the account list shrinks', async () => {
    const wrapper = await render()
    const next = wrapper.findAll('button').find(button => button.text() === 'traffic.next')!
    await next.trigger('click')
    await flushPromises()
    api.accounts.mockResolvedValue({ ...metadata, items: [], total: 0, page: 1, page_size: 20 })
    await wrapper.find('header button').trigger('click')
    await flushPromises()
    expect(api.accounts).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1 }))
    expect(next.attributes('disabled')).toBeDefined()
  })
  it('rejects invalid dates without replacing current results', async () => {
    const wrapper = await render()
    await wrapper.find('[data-testid="start-date"]').setValue('2026-12-09')
    await wrapper.find('form').trigger('submit')
    expect(wrapper.text()).toContain('traffic.invalidRange')
    expect(api.trend).toHaveBeenCalledTimes(1)
  })
  it('keeps saved data visible on failure and shows stale state', async () => {
    api.summary.mockResolvedValue({ ...metadata, stale: true, today_bytes: bytes, month_bytes: bytes })
    const wrapper = await render()
    expect(wrapper.text()).toContain('traffic.stale')
    api.summary.mockRejectedValueOnce(new Error('offline'))
    await wrapper.find('header button').trigger('click'); await flushPromises()
    expect(wrapper.text()).toContain('traffic.loadError')
    expect(wrapper.text()).toContain('Example')
  })
  it('uses zero values after collection began and stops polling on unmount', async () => {
    const zero = { client_received_bytes: 0, client_sent_bytes: 0, upstream_received_bytes: 0, upstream_sent_bytes: 0 }
    api.trend.mockResolvedValue({ ...metadata, start_date: metadata.today, end_date: metadata.today, points: [{ date: metadata.today, bytes: zero }] })
    const wrapper = await render()
    expect(wrapper.findComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([0])
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(30000)
    expect(api.summary).toHaveBeenCalledTimes(1)
  })
})

describe('formatTrafficBytes', () => {
  it('uses decimal units and rejects nonfinite values', () => {
    expect(formatTrafficBytes(0)).toBe('0 B')
    expect(formatTrafficBytes(999)).toBe('999 B')
    expect(formatTrafficBytes(1000)).toBe('1.00 KB')
    expect(formatTrafficBytes(1234567890)).toBe('1.23 GB')
    expect(formatTrafficBytes(Number.NaN)).toBe('—')
  })
})
