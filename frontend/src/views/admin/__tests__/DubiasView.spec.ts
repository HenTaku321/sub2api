import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DubiasView from '../DubiasView.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import SearchInput from '@/components/common/SearchInput.vue'

const { list } = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { list } } }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/composables/usePersistedPageSize', () => ({ getPersistedPageSize: () => 20 }))

describe('DubiasView', () => {
  it('searches OpenAI accounts and opens the dedicated test on demand', async () => {
    const row = { id: 42, name: 'test', platform: 'openai', type: 'apikey' }
    list.mockResolvedValue({ items: [row, { ...row, id: 44, type: 'bedrock' }], total: 2, pages: 1 })
    const wrapper = mount(DubiasView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /></div>' },
      DataTable: { props: ['data'], template: '<div><slot v-for="row in data" name="cell-actions" :row="row" /></div>' },
      PlatformTypeBadge: true, Icon: true, Pagination: true, AccountTestModal: true, SearchInput: true
    } } })
    await flushPromises()
    expect(list).toHaveBeenCalledWith(1, 20, expect.objectContaining({ platform: 'openai', lite: '1' }), expect.anything())
    const search = wrapper.getComponent(SearchInput)
    search.vm.$emit('update:modelValue', ' test ')
    search.vm.$emit('search', ' test ')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ search: 'test' }), expect.anything())
    const modal = wrapper.getComponent(AccountTestModal)
    expect(modal.props('show')).toBe(false)
    const [configure, unsupported] = wrapper.findAll('button.btn-primary')
    expect(unsupported.attributes('disabled')).toBeDefined()
    await configure.trigger('click')
    expect(modal.props()).toMatchObject({ show: true, fingerprintOnly: true, account: row })
    modal.vm.$emit('close')
    await flushPromises()
    expect(modal.props('show')).toBe(false)
    wrapper.unmount()
  })
})
