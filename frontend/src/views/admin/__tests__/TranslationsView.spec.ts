import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import TranslationsView from '../TranslationsView.vue'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'

const { list, create, update, getById, showError } = vi.hoisted(() => ({
  list: vi.fn(), create: vi.fn(), update: vi.fn(), getById: vi.fn(), showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: {
  accounts: { list, create, update, getById },
  groups: { getAll: async () => [] }, proxies: { getAllWithCount: async () => [] }
} }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/components/admin/account/AccountTestModal.vue', () => ({ default: { template: '<div />' } }))

function mountView() {
  return mount(TranslationsView, { global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /></div>' },
    DataTable: { props: ['data'], template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-name" :row="row" /><slot name="cell-targets" :row="row" /><slot name="cell-actions" :row="row" /></div></div>' },
    BaseDialog: { template: '<div><slot /></div>' },
    ProxySelector: true, GroupSelector: true, ConfirmDialog: true, Pagination: true
  } } })
}

const existing = { id: 867, name: 'DeepL account', platform: 'deepl', group_ids: [7], credentials: {
  deepl_plan: 'pro', translation_targets: { custom: 'ES' }, translation_max_chars: 800
} }

describe('TranslationsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    list.mockResolvedValue({ items: [existing], total: 1, page: 1, pages: 1 })
    getById.mockResolvedValue(existing)
  })

  it.each(['google', 'deepl'])('creates %s without AI controls and refreshes newest first', async platform => {
    expect(getModelsByPlatform(platform)).toEqual([])
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-testid="add-translation"]').trigger('click')
    await flushPromises()
    const button = wrapper.get('[data-testid="platform-button-' + platform + '"]')
    expect(button.find('svg').exists()).toBe(true)
    await button.trigger('click')
    expect(wrapper.text()).not.toContain('claude-')
    expect(wrapper.find('[data-testid="models-dev-capability-override"]').exists()).toBe(false)
    await wrapper.get('[data-testid="translation-name"]').setValue('translate')
    const limit = wrapper.get<HTMLInputElement>('[data-testid="translation-max-chars"]')
    expect(limit.element.value).toBe('5000')
    await limit.setValue('1200')
    const key = wrapper.find('form input[type="password"]')
    if (platform === 'deepl') await key.setValue('test-only')
    else expect(key.exists()).toBe(false)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    const payload = create.mock.calls[0][0]
    expect(payload).toMatchObject({ name: 'translate', platform, type: 'apikey', credentials: {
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
    await wrapper.get('[data-testid="edit-translation"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="platform-button-google"]').attributes('disabled')).toBeDefined()
    const limit = wrapper.get<HTMLInputElement>('[data-testid="translation-max-chars"]')
    expect(limit.element.value).toBe('800')
    for (const invalid of ['', '0', '1.5', '5001']) {
      await limit.setValue(invalid)
      await wrapper.get('form').trigger('submit')
      expect(update).not.toHaveBeenCalled()
    }
    await limit.setValue('1')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(867, expect.objectContaining({
      credentials: { ...existing.credentials, translation_max_chars: 1 }, group_ids: [7]
    }))
    wrapper.unmount()
  })
})
