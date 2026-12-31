import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AccountsView from '../AccountsView.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import Select from '@/components/common/Select.vue'
import TranslationsView from '../TranslationsView.vue'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'

const { list, create, update, getById, showError } = vi.hoisted(() => ({
  list: vi.fn(), create: vi.fn(), update: vi.fn(), getById: vi.fn(), showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: {
  accounts: { list, create, update, getById },
  groups: { getAll: async () => [
    { id: 7, name: 'Mixed', platform: 'composite' }, { id: 8, name: 'AI', platform: 'openai' },
    { id: 9, name: 'Google', platform: 'google' }, { id: 10, name: 'DeepL', platform: 'deepl' }
  ] }, proxies: { getAllWithCount: async () => [] }
} }))
vi.mock('@/api/admin/traffic', () => ({ trafficAPI: { accounts: vi.fn().mockResolvedValue({ accounts: {} }) } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/components/admin/account/AccountTestModal.vue', () => ({ default: { template: '<div />' } }))

function mountView() {
  return mount(TranslationsView, { global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /></div>' },
    DataTable: { name: 'DataTable', props: ['data', 'columns'], template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-name" :row="row" :value="row.name" /><slot name="cell-targets" :row="row" /><slot name="cell-actions" :row="row" /></div></div>' },
    BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
    ProxySelector: true, ProxyAdBanner: true, ConfirmDialog: true, Pagination: true, BulkEditAccountModal: true,
    AccountActionMenu: true, AccountStatsModal: true, TempUnschedStatusModal: true, TotpStepUpDialog: true,
    HelpTooltip: true, Icon: true, Teleport: true
  } } })
}

const existing = { id: 867, name: 'DeepL account', platform: 'deepl', type: 'apikey', proxy_id: null, status: 'active', concurrency: 5, priority: 1, group_ids: [7], credentials: {
  deepl_plan: 'pro', translation_targets: { custom: 'ES' }, translation_max_chars: 800
} }

describe('TranslationsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    update.mockResolvedValue(existing)
    create.mockResolvedValue(existing)
    list.mockResolvedValue({ items: [existing], total: 1, page: 1, pages: 1 })
    getById.mockResolvedValue(existing)
  })

  it('uses the account list with isolated filters and translation-only bulk scope', async () => {
    localStorage.setItem('account-filter-values', JSON.stringify({ platform: 'openai', search: 'unrelated' }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.getComponent(AccountsView).props('translationOnly')).toBe(true)
    expect(list.mock.calls[0][2]).toMatchObject({ platform: '__translation__', search: '', lite: '1', include_scheduler_score: '0' })
    const columns = wrapper.getComponent({ name: 'DataTable' }).props('columns')
    expect(columns.map((col: { key: string }) => col.key)).toEqual([
      'select', 'name', 'id', 'platform_type', 'targets', 'capacity', 'status', 'schedulable', 'traffic', 'groups', 'actions'
    ])
    const filters = wrapper.getComponent(AccountTableFilters).findAllComponents(Select)
    expect(filters).toHaveLength(3)
    expect(filters[0].props('options').map(option => option.value).sort()).toEqual(['', 'deepl', 'google'])
    expect(filters[2].props('options').map(option => option.value)).toEqual(['', 'ungrouped', '7', '9', '10'])
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.bulkEdit.submit')!.trigger('click')
    await flushPromises()
    expect(list.mock.calls[1][2].platform).toBe('__translation__')
    wrapper.unmount()
  })

  it.each(['google', 'deepl'])('creates %s without AI controls and refreshes newest first', async platform => {
    expect(getModelsByPlatform(platform)).toEqual([])
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.createAccount')!.trigger('click')
    await flushPromises()
    const button = wrapper.get('[data-testid="platform-button-' + platform + '"]')
    expect(button.find('svg').exists()).toBe(true)
    if (platform === 'deepl') {
      await wrapper.get('[data-tour="account-form-groups"] input[value="9"]').setValue(true)
    }
    await button.trigger('click')
    expect(wrapper.text()).not.toContain('claude-')
    expect(wrapper.find('[data-testid="models-dev-capability-override"]').exists()).toBe(false)
    await wrapper.get('[data-tour="account-form-name"]').setValue('translate')
    const limit = wrapper.get<HTMLInputElement>('[data-testid="translation-max-chars"]')
    expect(limit.element.value).toBe('5000')
    await limit.setValue('1200')
    await wrapper.get('[data-tour="account-form-groups"] input[value="7"]').setValue(true)
    expect(wrapper.find('[data-tour="account-form-groups"] input[value="8"]').exists()).toBe(false)
    const key = wrapper.find('form input[type="password"]')
    if (platform === 'deepl') await key.setValue('test-only')
    else expect(key.exists()).toBe(false)
    await wrapper.get('#create-account-form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    const payload = create.mock.calls[0][0]
    expect(payload).toMatchObject({ name: 'translate', platform, group_ids: [7], type: 'apikey', credentials: {
      translation_max_chars: 1200,
      translation_targets: { [platform + '-zh']: platform === 'google' ? 'zh-CN' : 'ZH-HANS' }
    } })
    expect(payload.credentials.api_key).toBe(platform === 'google' ? undefined : 'test-only')
    expect(payload.extra).toBeUndefined()
    expect(list).toHaveBeenCalledTimes(2)
    expect(list.mock.calls[1][2]).toMatchObject({ platform: '__translation__', sort_by: 'id', sort_order: 'desc' })
    wrapper.unmount()
  })

  it('displays existing accounts and preserves redacted DeepL keys, groups and models on edit', async () => {
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('DeepL account')
    expect(wrapper.text()).toContain('custom → ES')
    await wrapper.findAll('button').find(button => button.text() === 'common.edit')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-tour="account-form-groups"]').exists()).toBe(false)
    expect(wrapper.get('button#deepl-plan').text()).toContain('DeepL API Pro')
    const limit = wrapper.get<HTMLInputElement>('[data-testid="translation-max-chars"]')
    expect(limit.element.value).toBe('800')
    for (const invalid of ['', '0', '1.5', '5001']) {
      await limit.setValue(invalid)
      await wrapper.get('#edit-account-form').trigger('submit')
      expect(update).not.toHaveBeenCalled()
    }
    await limit.setValue('1')
    await wrapper.get('#edit-account-form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(867, expect.objectContaining({
      credentials: { ...existing.credentials, translation_max_chars: 1 }
    }))
    expect(update.mock.calls[0][1]).not.toHaveProperty('group_ids')
    expect(wrapper.text()).toContain('DeepL account')
    wrapper.unmount()
  })
})
