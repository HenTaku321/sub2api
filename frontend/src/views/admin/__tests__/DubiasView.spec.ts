import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DubiasView from '../DubiasView.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import SearchInput from '@/components/common/SearchInput.vue'

const { list, plans, status, create, refresh, history } = vi.hoisted(() => ({
  list: vi.fn(), plans: vi.fn(), status: vi.fn(), create: vi.fn(), refresh: vi.fn(), history: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { list, getAvailableModels: async () => [] } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/api/admin/dubias', () => ({ dubiasAPI: { list: plans, status, create, refresh, history } }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string, args?: { count?: number }) => args?.count ? key + args.count : key })
}))
vi.mock('@/composables/usePersistedPageSize', () => ({ getPersistedPageSize: () => 20 }))

function mountView() {
  return mount(DubiasView, { global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /></div>' },
    DataTable: {
      props: ['data'],
      template: `<div><div v-for="row in data" :key="row.id">
        <slot name="cell-prediction" :row="row" /><slot name="cell-status" :row="row" />
        <slot name="cell-actions" :row="row" /></div><slot v-if="!data.length" name="empty" /></div>`
    },
    BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
    ConfirmDialog: true, PlatformTypeBadge: true, Icon: true, Pagination: true, AccountTestModal: true, SearchInput: true
  } } })
}

describe('DubiasView', () => {
  it('searches OpenAI accounts and opens the dedicated test on demand', async () => {
    plans.mockResolvedValue({ items: [], total: 0, pages: 1 })
    const data = { codex_version: '0.178.0', codex_source: 'synced', timezone: 'UTC', references: { built_at: '2026-12-14', embedded_at: '2026-12-11', source: 'online', model_count: 83 } }
    status.mockResolvedValue(data)
    refresh.mockResolvedValue({ ...data, references: { ...data.references, checking: true } })
    const row = { id: 42, name: 'test', platform: 'openai', type: 'apikey' }
    list.mockResolvedValue({ items: [row, { ...row, id: 43 }, { ...row, id: 44, type: 'bedrock' }], total: 2, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(plans).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('2026-12-14')
    const bank = wrapper.get('[aria-labelledby="dubias-bank"]')
    const codex = wrapper.get('[aria-labelledby="dubias-codex"]')
    expect(bank.get('strong').element.parentElement?.textContent).toContain('dubias.models83')
    expect(codex.text()).toContain('0.178.0')
    expect(codex.text()).toContain('dubias.synced')
    expect(codex.find('button').exists()).toBe(false)
    await bank.get('button').trigger('click')
    await flushPromises()
    expect(bank.text()).toContain('dubias.checking')
    expect(codex.text()).not.toContain('dubias.checking')
    expect(refresh).toHaveBeenCalledOnce()
    vm.switchView('accounts')
    await flushPromises()
    expect(list).toHaveBeenCalledWith(1, 20, expect.objectContaining({ platform: 'openai', lite: '1' }), expect.anything())
    const search = wrapper.getComponent(SearchInput)
    search.vm.$emit('update:modelValue', ' test ')
    search.vm.$emit('search', ' test ')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ search: 'test' }), expect.anything())
    const modal = wrapper.getComponent(AccountTestModal)
    expect(modal.props('show')).toBe(false)
    const [configure, , unsupported] = wrapper.findAll('button.btn-primary').filter(b => b.text().includes('fingerprint.configure'))
    expect(unsupported.attributes('disabled')).toBeDefined()
    await configure.trigger('click')
    expect(modal.props()).toMatchObject({ show: true, fingerprintOnly: true, account: row })
    modal.vm.$emit('close')
    await flushPromises()
    expect(modal.props('show')).toBe(false)
    vm.selectPage()
    vm.openEditor()
    await flushPromises()
    await wrapper.get('input[name="model_id"]').setValue('gpt-test')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(create).toHaveBeenCalledWith([42, 43], 'gpt-test', {
      cron_expression: '0 0 * * *', max_results: 100, enabled: true, use_codex: true,
      fingerprint_warmup: false, fingerprint_concurrent: false
    })
    expect(vm.view).toBe('plans')
    wrapper.unmount()
  })

  it('shows a tentative ranking separately from the last full score in the plan and history', async () => {
    const latest = {
      status: 'partial', started_at: '2026-12-17T01:00:00Z', elapsed_ms: 500,
      ranking: { decision: 'partial', used_outputs: 2, family: 'New family', built_at: '2026-12-14', results: [{ display_name: 'Tentative model', probability: null }] },
      samples: [{ sample: 1, error: 'Upstream unavailable', diagnostic: { stage: 'stream', http_status: 200, code: 'upstream_error' } }]
    }
    const row = { id: 4, account_name: 'Demo', model_id: 'gpt-test', last_scored: { display_name: 'Previous model' }, latest }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    history.mockResolvedValue({ items: [latest], total: 1, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('Previous model')
    expect(wrapper.text()).toContain('dubias.lastValid')
    expect(wrapper.text()).toContain('dubias.partial2')
    await wrapper.findAll('button').find(b => b.text().includes('dubias.history'))!.trigger('click')
    await flushPromises()
    expect(wrapper.get('details').text()).toContain('1. Tentative model')
    expect(wrapper.get('details').text()).toContain('fingerprint.partial2')
    expect(wrapper.get('details details').text()).toContain('upstream_error')
    expect(wrapper.text()).not.toContain('fingerprint.retrySample')
    expect(wrapper.get('details').text()).not.toContain('%')
    wrapper.unmount()
  })

  it('marks simultaneous score changes and preserves the previous candidate after HTTP 429', async () => {
    const latest = {
      status: 'failed', started_at: '2026-12-16T01:00:00Z', elapsed_ms: 400, error: 'Too many requests',
      diagnostic: { stage: 'http', http_status: 429, completed: 2, sample: 3, elapsed_ms: 50, request_id: 'req-429' },
      samples: [{ sample: 1, candidate: 'First sample' }]
    }
    const scored = {
      status: 'scored', started_at: '2026-12-15T01:00:00Z', model_changed: true, family_changed: true, bank_changed: true,
      previous: { display_name: 'Old model', family: 'Old family', built_at: '2026-12-11' },
      ranking: { decision: 'scored', family: 'New family', built_at: '2026-12-14', results: [{ display_name: 'New model', probability: 0.76 }] }
    }
    const row = { id: 3, account_name: 'Demo', model_id: 'gpt-test', last_scored: { display_name: 'New model' }, latest }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    history.mockResolvedValue({ items: [latest, scored], total: 2, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('HTTP 429')
    expect(wrapper.text()).toContain('New model')
    expect(wrapper.text()).toContain('dubias.lastValid')
    await wrapper.findAll('button').find(b => b.text().includes('dubias.history'))!.trigger('click')
    await flushPromises()
    expect(history).toHaveBeenCalledWith(3, 1)
    const reports = wrapper.findAll('details')
    expect(reports[0].text()).toContain('req-429')
    expect(reports[0].text()).toContain('First sample')
    expect(reports[1].text()).toContain('dubias.modelChanged')
    expect(reports[1].text()).toContain('dubias.familyChanged')
    expect(reports[1].text()).toContain('dubias.bankChanged')
    expect(reports[1].text()).toContain('Old model')
    expect(reports[1].text()).toContain('76.00%')
    wrapper.unmount()
  })
})
