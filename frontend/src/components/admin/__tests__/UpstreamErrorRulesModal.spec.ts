import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UpstreamErrorRulesModal from '../UpstreamErrorRulesModal.vue'

const api = vi.hoisted(() => ({ loadRules: vi.fn(), saveRules: vi.fn(), previewRules: vi.fn() }))
const app = vi.hoisted(() => ({ showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin/upstreamErrorRules', () => api)
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn() }))
vi.mock('@/api/admin/groups', () => ({ list: vi.fn() }))
enableAutoUnmount(afterEach)
beforeEach(() => vi.resetAllMocks())

const builtIn = { id: 'model_unavailable', name: 'Model unavailable', enabled: true, max_switches: 0 }
const defaultOverride = { id: builtIn.id, enabled: true, max_switches: 0 }

function rule(id: string) {
  return { id, name: id, enabled: true, scope: 'global', scope_ids: [], error_code: '', pattern: '', keywords: ['model turns'], action: 'switch', max_switches: 1 }
}

async function open() {
  const wrapper = mount(UpstreamErrorRulesModal, { global: { stubs: {
    BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
    ConfirmDialog: { props: ['show'], template: '<button v-if="show" id="confirm" @click="$emit(\'confirm\')" />' },
    Icon: true, UpstreamRuleTargets: true
  } } })
  await flushPromises()
  return wrapper
}

describe('upstream HTTP error rules', () => {
  it('previews the draft without saving and clears stale results on edit', async () => {
    api.loadRules.mockResolvedValue({ rules: [], built_in_rules: [builtIn] })
    api.previewRules.mockResolvedValue({ match: { ...rule('one'), source: 'custom' }, requires_account_state: false })
    const wrapper = await open()
    await wrapper.get('[data-test=add]').trigger('click')
    expect(wrapper.text()).toContain('upstreamRules.broad')
    await wrapper.get('[data-test=name]').setValue('one')
    await wrapper.get('[data-test=keywords]').setValue(' model turns \n\n当前会话模型已回复')
    await wrapper.get('[data-test=sample]').setValue('100 model turns')
    await wrapper.get('[data-test=preview]').trigger('click')
    await flushPromises()
    expect(api.previewRules).toHaveBeenCalledWith({ rules: [expect.objectContaining({
      name: 'one', keywords: ['model turns', '当前会话模型已回复'], max_switches: 1
    })], built_in_rules: [defaultOverride] }, expect.objectContaining({ status: 400, body: '100 model turns' }))
    expect(api.saveRules).not.toHaveBeenCalled()
    expect(wrapper.get('[role=status]').text()).toContain('upstreamRules.matched')
    await wrapper.get('[data-test=sample]').setValue('something else')
    expect(wrapper.find('[role=status]').exists()).toBe(false)
  })

  it('saves enabled state and priority in list order', async () => {
    api.loadRules.mockResolvedValue({ rules: [rule('one'), rule('two')], built_in_rules: [builtIn] })
    const wrapper = await open()
    await wrapper.get('input[type=checkbox]').setValue(false)
    await wrapper.get('button[title="admin.accounts.upstreamRules.down"]').trigger('click')
    await wrapper.get('[data-test=save]').trigger('click')
    await flushPromises()
    expect(api.saveRules).toHaveBeenCalledWith({
      rules: [{ ...rule('two'), status_codes: [400] }, { ...rule('one'), enabled: false, status_codes: [400] }],
      built_in_rules: [defaultOverride]
    })
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('saves an explicit empty list when the preset is deleted', async () => {
    api.loadRules.mockResolvedValue({ rules: [rule('one')], built_in_rules: [builtIn] })
    const wrapper = await open()
    await wrapper.get('button[title="common.delete"]').trigger('click')
    await wrapper.get('#confirm').trigger('click')
    await wrapper.get('[data-test=save]').trigger('click')
    expect(api.saveRules).toHaveBeenCalledWith({ rules: [], built_in_rules: [defaultOverride] })
  })

  it('previews conditional built-ins, invalidates on change and restores only the built-in draft', async () => {
    api.loadRules.mockResolvedValue({ rules: [rule('one')], built_in_rules: [builtIn] })
    api.previewRules.mockResolvedValue({ match: { ...builtIn, source: 'built_in', action: 'return' }, requires_account_state: true })
    const wrapper = await open()
    await wrapper.get('button[title="common.edit"]').trigger('click')
    await wrapper.get('[data-test=statuses]').setValue('404, 429 503，404')
    await wrapper.get('[data-test=limit-model_unavailable]').setValue('2')
    await wrapper.get('[data-test=toggle-model_unavailable]').setValue(false)
    await wrapper.get('[data-test=status]').setValue('404')
    await wrapper.get('[data-test=path]').setValue('messages')
    await wrapper.get('[data-test=preview]').trigger('click')
    await flushPromises()
    const rules = [{ ...rule('one'), status_codes: [404, 429, 503] }]
    expect(api.previewRules).toHaveBeenCalledWith({
      rules, built_in_rules: [{ id: builtIn.id, enabled: false, max_switches: 2 }]
    }, expect.objectContaining({ status: 404, path: 'messages' }))
    expect(wrapper.get('[role=status]').text()).toContain('upstreamRules.disabled')
    expect(wrapper.get('[role=status]').text()).toContain('upstreamRules.depends')
    await wrapper.get('[data-test=restore]').trigger('click')
    expect(wrapper.find('[role=status]').exists()).toBe(false)
    expect(api.saveRules).not.toHaveBeenCalled()
    await wrapper.get('[data-test=save]').trigger('click')
    expect(api.saveRules).toHaveBeenCalledWith({ rules, built_in_rules: [defaultOverride] })
  })

  it('rejects empty or invalid statuses instead of silently matching 400', async () => {
    api.loadRules.mockResolvedValue({ rules: [rule('one')], built_in_rules: [builtIn] })
    const wrapper = await open()
    await wrapper.get('button[title="common.edit"]').trigger('click')
    for (const value of ['', '399', '400,600', '4xx']) {
      await wrapper.get('[data-test=statuses]').setValue(value)
      await wrapper.get('[data-test=save]').trigger('click')
    }
    expect(app.showError).toHaveBeenCalledTimes(4)
    expect(api.saveRules).not.toHaveBeenCalled()
  })

  it('prevents accidental clearing on load failure', async () => {
    api.loadRules.mockRejectedValue(new Error('offline'))
    const wrapper = await open()
    expect(wrapper.get('[role=alert]').text()).toContain('offline')
    expect(wrapper.get('[data-test=save]').attributes('disabled')).toBeDefined()
  })
})
