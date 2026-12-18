import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import OpsErrorLogTable from '../OpsErrorLogTable.vue'
import zhLocale from '@/i18n/locales/zh'
import enLocale from '@/i18n/locales/en'
import type { OpsErrorLog } from '@/api/admin/ops'

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

const TooltipStub = { template: '<div><slot /></div>' }
const PaginationStub = { template: '<div class="pagination-stub" />' }

function mountTable(row: Partial<OpsErrorLog>) {
  const base = {
    id: 1,
    created_at: '2026-06-05T23:59:50Z',
    phase: 'upstream',
    type: '',
    error_owner: 'provider',
    error_source: 'upstream_http',
    severity: 'error',
    status_code: 529,
    platform: 'anthropic',
    model: 'claude-opus-4-8',
    resolved: false,
    client_request_id: '',
    request_id: 'req-1',
    message: 'boom',
    user_email: '',
    account_name: '',
    group_name: '',
    ...row,
  } as OpsErrorLog

  return mount(OpsErrorLogTable, {
    props: { rows: [base], total: 1, loading: false, page: 1, pageSize: 20 },
    global: { stubs: { 'el-tooltip': TooltipStub, Pagination: PaginationStub } },
  })
}

describe('OpsErrorLogTable user/api-key/account columns', () => {
  // 回归:上游错误行(phase=upstream, owner=provider)以前在单一「用户」列里只显示账号、
  // 丢失用户;现在用户/API Key/账号各占独立列,三者同时可见。
  it('renders user, api key and account in separate columns for an upstream row', () => {
    const wrapper = mountTable({
      user_id: 2,
      user_email: 'alice@test.com',
      api_key_id: 5,
      api_key_name: 'my-key',
      account_id: 9,
      account_name: 'acct-A',
    })

    const text = wrapper.text()
    expect(text).toContain('alice@test.com') // 用户列(上游行也显示用户)
    expect(text).toContain('my-key') // API Key 列
    expect(text).toContain('acct-A') // 账号列
  })

  it('shows the deleted badge for a soft-deleted api key', () => {
    const wrapper = mountTable({
      api_key_id: 5,
      api_key_name: 'old-key',
      api_key_deleted: true,
    })

    expect(wrapper.text()).toContain('old-key')
    expect(wrapper.text()).toContain('admin.ops.errorLog.keyDeletedBadge')
  })
})

describe('OpsErrorLogTable column order', () => {
  it('puts time and response content first for ops without changing time sorting', async () => {
    const wrapper = mountTable({})
    await wrapper.setProps({ summaryFirst: true })

    const headers = wrapper.findAll('thead th')
    expect(headers.slice(0, 3).map((header) => header.text())).toEqual([
      'admin.ops.errorLog.time',
      'admin.ops.errorLog.message',
      'admin.ops.errorLog.user',
    ])
    expect(wrapper.findAll('tbody td')[1].text()).toBe('boom')

    await headers[0].trigger('click')
    expect(wrapper.emitted('sort')).toEqual([['created_at', 'asc']])
    wrapper.unmount()
  })

  it('preserves the usage column order and visibility by default', async () => {
    const wrapper = mountTable({})
    await wrapper.setProps({ visibleColumnKeys: ['created_at', 'user', 'message'] })

    expect(wrapper.findAll('thead th').map((header) => header.text())).toEqual([
      'admin.ops.errorLog.user',
      'admin.ops.errorLog.message',
      'admin.ops.errorLog.time',
    ])
    wrapper.unmount()
  })
})

// 防回归:组件用 admin.ops.errorLog.* 命名空间。若 i18n 键写错命名空间(如误放到
// errorDetail),真实 vue-i18n 会回退返回 key 本身 → 界面显示原始路径字符串。
// 这里用真实 locale 校验键确实可解析(返回译文而非 key)。
// 防回归:组件用 admin.ops.errorLog.* 命名空间。若键写错命名空间(如误放到
// errorDetail),界面会显示原始路径字符串而非译文。vitest 的 vue-i18n 为 runtime-only
// (无消息编译器,t() 对任何键都回退返回 key),故直接校验 locale 对象的命名空间含这些键。
describe('OpsErrorLogTable i18n keys exist in the errorLog namespace', () => {
  const locales: Record<string, any> = { zh: zhLocale, en: enLocale }
  for (const [name, msgs] of Object.entries(locales)) {
    it(`has apiKey & keyDeletedBadge for ${name}`, () => {
      const errorLog = msgs?.admin?.ops?.errorLog
      expect(errorLog?.apiKey).toBeTruthy()
      expect(errorLog?.keyDeletedBadge).toBeTruthy()
    })
  }
})


describe('inline retries', () => {
  it('opens saved request details from the row and error messages without toggling attempts', async () => {
    const wrapper = mountTable({
      id: 72, outcome: 'failed', attempt_trace_id: 'saved',
      attempts: [{ upstream_status_code: 503, message: 'provider busy' }],
    })
    await wrapper.setProps({ showOutcome: true })
    await wrapper.get('tbody tr').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[72]])
    expect(wrapper.find('.attempts').exists()).toBe(false)
    await wrapper.get('tbody .error-col-message [title="provider busy"]').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[72], [72]])
    await wrapper.get('.trace-action').trigger('click')
    await wrapper.get('.attempts .attempt-message button').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[72], [72], [72]])
    expect(wrapper.get('.trace-action').attributes('aria-expanded')).toBe('true')
    wrapper.unmount()
  })

  it('only opens details after a live request has been saved', async () => {
    const wrapper = mountTable({ id: 0, outcome: 'live', attempt_trace_id: 'trace', attempts: [{ message: 'temporary' }] })
    await wrapper.setProps({ showOutcome: true })
    await wrapper.get('tbody tr').trigger('click')
    expect(wrapper.find('.attempts .attempt-message button').exists()).toBe(false)
    await wrapper.get('.attempts .attempt-message').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toBeUndefined()
    await wrapper.setProps({ rows: [{ ...wrapper.props('rows')[0], id: 91, outcome: 'recovered' }] })
    await wrapper.get('tbody tr').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[91]])
    expect(wrapper.find('.attempts').exists()).toBe(true)
    wrapper.unmount()
  })

  it('keeps the usage action column in flow and the full-width trace aligned with visible columns', async () => {
    const wrapper = mountTable({
      client_ip: '127.0.0.1',
      attempts: [{ account_id: 42, upstream_status_code: 429, message: 'rate limited' }],
    })
    expect(wrapper.get('thead th:last-child').classes()).toContain('sticky-col-right')
    await wrapper.setProps({ showOutcome: true, visibleColumnKeys: ['status', 'created_at', 'client_ip', 'actions'] })
    expect(wrapper.find('.sticky-col').exists()).toBe(false)
    expect(wrapper.find('tbody td[colspan]').exists()).toBe(false)
    await wrapper.get('.chain').trigger('click')
    expect(wrapper.get('tbody td[colspan]').attributes('colspan')).toBe('4')
    expect(wrapper.text()).toContain('usage.ipGeo.batchFetch')
    expect(wrapper.get('tbody .error-col-created_at').text()).toContain('127.0.0.1')

    await wrapper.setProps({ visibleColumnKeys: ['status', 'created_at', 'actions'] })
    expect(wrapper.text()).not.toContain('usage.ipGeo.batchFetch')
    expect(wrapper.text()).not.toContain('127.0.0.1')
    expect(wrapper.get('tbody td[colspan]').attributes('colspan')).toBe('4')
    const control = (key: string) => wrapper.findAll('button').find(b => b.text() === 'admin.ops.errorLog.' + key)!
    await control('collapseAll').trigger('click')
    expect(wrapper.find('tbody td[colspan]').exists()).toBe(false)
    await control('expandAll').trigger('click')
    expect(wrapper.get('tbody td[colspan]').text()).toContain('rate limited')
    expect(wrapper.emitted('openErrorDetail')).toBeUndefined()
    wrapper.unmount()
  })

  it('groups consecutive attempts and keeps an open trace expanded when it becomes history', async () => {
    const wrapper = mountTable({
      id: 0, outcome: 'live', attempt_trace_id: 'one',
      attempts: [
        { account_id: 861, message: 'repeated', upstream_status_code: 403 },
        { account_id: 861, message: 'repeated', upstream_status_code: 403 },
        { account_id: 861, message: 'rate', upstream_status_code: 429 }
      ]
    })
    await wrapper.setProps({ showOutcome: true, status: 429 })
    expect(wrapper.get('.chain').text()).toContain('403×2→429')
    expect(wrapper.get('.chain .ring-2').text()).toBe('429')
    expect(wrapper.text()).not.toContain('repeated')
    await wrapper.get('.trace-action').trigger('click')
    expect(wrapper.get('.attempts').text()).toContain('repeated')
    const original = wrapper.props('rows')[0]
    await wrapper.setProps({ rows: [{ ...original, id: 23, outcome: 'failed' }] })
    expect(wrapper.get('.attempts').text()).toContain('repeated')
    await wrapper.get('.attempts button[title="admin.ops.errorLog.expandGroup"]').trigger('click')
    expect(wrapper.get('.attempts').text().match(/repeated/g)).toHaveLength(2)
    await wrapper.get('.chain').trigger('click')
    expect(wrapper.find('.attempts').exists()).toBe(false)
    expect(wrapper.emitted('openErrorDetail')).toBeUndefined()
    await wrapper.get('button[title="admin.ops.errorLog.details"]').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[23]])
    wrapper.unmount()
  })

  it('updates the countdown and keeps the actual message and confirmed recovery separate from planned switches', async () => {
    const event = { account_id: 5, at_unix_ms: 3000, started_at_ms: 1000, upstream_status_code: 429, message: 'Upstream rate limit exceeded' }
    const wrapper = mountTable({
      id: 0, attempt_trace_id: 'trace', outcome: 'live', message: 'gateway',
      attempts: [{ ...event, decision: { action: 'retry', retry_count: 2, retry_limit: 10, delay_ms: 10000 } }],
    })
    await wrapper.setProps({ showOutcome: true, now: 5000 })
    expect(wrapper.get('tbody .error-col-message').text()).toContain(event.message)
    expect(wrapper.get('.trace-action').text()).toContain('2/10 · admin.ops.errorLog.waiting 8s')
    expect(wrapper.get('tbody .error-col-elapsed').text()).toContain('4.0s')
    await wrapper.setProps({ now: 9000 })
    expect(wrapper.get('.trace-action').text()).toContain('4s')
    const row = wrapper.props('rows')[0]
    await wrapper.setProps({ rows: [{ ...row, attempts: [{ ...event, decision: { action: 'switch', switch_count: 1 } }] }] })
    expect(wrapper.get('tbody .error-col-elapsed').text()).toContain('admin.ops.errorLog.noSwitch')
    await wrapper.setProps({ rows: [{ ...row, id: 24, outcome: 'recovered', attempts: [{ ...event, decision: { action: 'switch', next_account_id: 8 } }] }] })
    expect(wrapper.get('.trace-action').text()).toContain('admin.ops.errorLog.recoveredOn #8')
    expect(wrapper.get('tbody .error-col-elapsed').text()).toContain('admin.ops.errorLog.switchCount')
    expect(wrapper.get('.chain').text()).toBe('429→✓')
    expect(wrapper.find('.attempts').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the endpoints of long chains and reveals every intermediate error on click', async () => {
    const wrapper = mountTable({ attempts: [503, 400, 502, 429].map(upstream_status_code => ({ upstream_status_code })) })
    await wrapper.setProps({ showOutcome: true })
    expect(wrapper.get('.chain').text()).toBe('503…429')
    await wrapper.get('.chain').trigger('click')
    expect(wrapper.findAll('.attempts b').map(b => b.text())).toEqual(['503', '400', '502', '429'])
    wrapper.unmount()
  })

  it('supports routing errors without attempts and keeps balance and sort actions accessible', async () => {
    const wrapper = mountTable({ outcome: 'failed', phase: 'routing', user_id: 4, user_email: 'user@example.com', group_name: 'Group 1', status_code: 503 })
    await wrapper.setProps({ showOutcome: true, userClickable: true, visibleColumnKeys: ['model', 'account', 'group', 'status', 'message', 'created_at', 'elapsed', 'actions'] })
    expect(wrapper.findAll('thead th').map(th => th.text().replace('admin.ops.errorLog.', ''))).toEqual([
      'result', 'modelUpstream', 'accountGroup', 'attempts', 'reasonAction', 'duration', 'updated', '',
    ])
    expect(wrapper.get('.chain').text()).toBe('503')
    expect(wrapper.get('tbody .error-col-message').text()).toContain('boom')
    expect(wrapper.get('tbody .error-col-account').text()).toContain('Group 1')
    expect(wrapper.get('tbody .error-col-elapsed').text()).toBe('—')
    await wrapper.get('thead .error-col-status').trigger('click')
    expect(wrapper.emitted('sort')?.[0][0]).toEqual('status_code')
    await wrapper.get('tbody tr').trigger('click')
    expect(wrapper.emitted('openErrorDetail')).toEqual([[1]])
    await wrapper.get('.trace-action').trigger('click')
    await wrapper.get('.attempts button').trigger('click')
    expect(wrapper.emitted('userClick')).toEqual([[4, 'user@example.com']])
    expect(wrapper.emitted('openErrorDetail')).toEqual([[1]])
    wrapper.unmount()
  })
})
