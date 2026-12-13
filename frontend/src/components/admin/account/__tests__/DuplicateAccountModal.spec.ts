import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DuplicateAccountModal from '../DuplicateAccountModal.vue'
import type { Account } from '@/types'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'

const { duplicate, showSuccess, showError } = vi.hoisted(() => ({
  duplicate: vi.fn(), showSuccess: vi.fn(), showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { duplicate } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError }) }))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})

const source = { id: 42, name: 'relay', platform: 'openai', type: 'apikey', credentials: { api_key: 'not-for-display' } } as Account
const createWrapper = () => mount(DuplicateAccountModal, {
  props: { show: true, account: source },
  global: { stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } } }
})

beforeEach(() => {
  vi.clearAllMocks()
  duplicate.mockResolvedValue({ id: 43, name: 'new relay', platform: 'anthropic' })
})

describe('DuplicateAccountModal', () => {
  it('submits the chosen target and name, without exposing credentials', async () => {
    const wrapper = createWrapper()
    expect(wrapper.get('input').element.value).toBe('relay (Copy)')
    expect(wrapper.get('select').element.value).toBe('openai')
    expect(wrapper.text()).not.toContain('not-for-display')
    expect(wrapper.find('option[value="antigravity"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('admin.accounts.duplicateCrossPlatformHint')
    await wrapper.get('input').setValue('new relay')
    await wrapper.get('select').setValue('anthropic')
    expect(wrapper.text()).toContain('admin.accounts.duplicateCrossPlatformHint')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(duplicate).toHaveBeenCalledWith(42, {
      name: 'new relay',
      platform: 'anthropic',
      model_mapping: Object.fromEntries(getModelsByPlatform('anthropic').map((model) => [model, model]))
    })
    expect(wrapper.emitted('duplicated')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(showSuccess).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('resets the model whitelist to the target platform defaults for same-platform copies', async () => {
    const wrapper = createWrapper()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(duplicate).toHaveBeenCalledWith(42, {
      name: 'relay (Copy)',
      platform: 'openai',
      model_mapping: Object.fromEntries(getModelsByPlatform('openai').map((model) => [model, model]))
    })
    wrapper.unmount()
  })

  it('keeps the form open after failure and blocks concurrent submissions', async () => {
    let rejectRequest!: (error: Error) => void
    duplicate.mockImplementationOnce(() => new Promise((_, reject) => { rejectRequest = reject }))
    const wrapper = createWrapper()
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    expect(duplicate).toHaveBeenCalledTimes(1)
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('select').attributes('disabled')).toBeDefined()
    rejectRequest(new Error('network timeout'))
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('network timeout')
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(duplicate).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('duplicated')).toHaveLength(1)
    wrapper.unmount()
  })

  it('rejects blank names and resets options when reopened for another account', async () => {
    const wrapper = createWrapper()
    await wrapper.get('input').setValue('   ')
    await wrapper.get('form').trigger('submit')
    expect(duplicate).not.toHaveBeenCalled()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, account: { ...source, id: 55, name: 'another', platform: 'anthropic' } })
    expect(wrapper.get('input').element.value).toBe('another (Copy)')
    expect(wrapper.get('select').element.value).toBe('anthropic')
    wrapper.unmount()
  })
})
