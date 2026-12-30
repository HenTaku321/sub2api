import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import zh from '@/i18n/locales/zh'
import ModelEffectsView from '../ModelEffectsView.vue'
import ModelEffectQuickTest from '@/components/admin/account/ModelEffectQuickTest.vue'
import ModelEffectFrame from '@/components/admin/account/ModelEffectFrame.vue'
import Select from '@/components/common/Select.vue'

const { list, getById, getAvailableModels, post, replace, route, copy } = vi.hoisted(() => ({
  list: vi.fn(), getById: vi.fn(), getAvailableModels: vi.fn(), post: vi.fn(),
  replace: vi.fn(), route: { query: {} as { account?: string } }, copy: vi.fn()
}))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { list, getById, getAvailableModels } } }))
vi.mock('@/api/client', () => ({ apiClient: { post } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))

const account = { id: 2, platform: 'openai', type: 'apikey', name: 'Example' }
const source = '<html><head></head><body><script>ignored()</script><div id="burger"></div></body></html>'
function response(text = source) {
  const event = { type: 'effect_result', text, model: 'mapped-id', data: { probe_id: 'abcdefghijklmnop', elapsed_ms: 1234 } }
  return { data: 'data: ' + JSON.stringify(event) + '\n\ndata: {"type":"test_complete","success":true}\n\n' }
}
function view() {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  const wrapper = mount(ModelEffectQuickTest, {
    global: {
      plugins: [i18n],
      stubs: {
        AppLayout: { template: '<div><slot /></div>' }, Icon: true, PlatformTypeBadge: true,
        BaseDialog: { template: '<div><slot /></div>' }, Pagination: true
      }
    }
  })
  const button = (label: string) => wrapper.findAll('button').find(b => b.text().includes(label))!
  return { wrapper, button }
}

enableAutoUnmount(afterEach)
describe('model effects page', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    route.query = { account: '2' }
    getById.mockResolvedValue(account)
    getAvailableModels.mockResolvedValue([{ id: 'gpt-image-2' }, { id: 'alias' }, { id: 'another' }])
    post.mockResolvedValue(response())
  })

  it('defaults to plans and opens the quick dialog only for a shortcut or explicit action', async () => {
    const mountPage = () => mount(ModelEffectsView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { DubiasView: true, ModelEffectQuickTest: true, BaseDialog: { name: 'BaseDialog', template: '<div><slot /></div>' } }
    } })
    route.query = {}
    const plans = mountPage()
    expect(plans.getComponent({ name: 'DubiasView' }).props('effects')).toBe(true)
    expect(plans.findComponent(ModelEffectQuickTest).exists()).toBe(false)
    plans.getComponent({ name: 'DubiasView' }).vm.$emit('quick', 2)
    expect(replace).toHaveBeenCalledWith({ query: { quick: '1', account: '2' } })
    route.query = { account: '2' }
    const shortcut = mountPage()
    expect(shortcut.findComponent(ModelEffectQuickTest).exists()).toBe(true)
    shortcut.getComponent({ name: 'BaseDialog' }).vm.$emit('close')
    expect(replace).toHaveBeenCalledWith({ query: { quick: undefined, account: undefined } })
    expect(post).not.toHaveBeenCalled()
  })

  it('opens an account shortcut without generating, then previews and replays locally', async () => {
    const { wrapper, button } = view()
    await flushPromises()
    expect(getById).toHaveBeenCalledWith(2)
    expect(post).not.toHaveBeenCalled()
    expect(wrapper.getComponent(Select).props('options')).toEqual([
      { value: 'alias', label: 'alias' }, { value: 'another', label: 'another' }
    ])
    await button('开始测试').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/accounts/2/test', { model_id: 'alias', mode: 'effect', effect_prompt: '', use_codex: false, fingerprint_warmup: false }, expect.anything())
    expect(wrapper.text()).toContain('mapped-id')
    const frame = wrapper.get('iframe')
    expect(frame.attributes('sandbox')).toBe('allow-same-origin')
    expect(frame.attributes('srcdoc')).not.toContain('ignored')
    wrapper.getComponent(ModelEffectFrame).vm.$emit('checked', { visible: true, marker: false, moved: true, animated: true })
    await flushPromises()
    expect(wrapper.text()).toContain('旧答案')
    await button('重播').trigger('click')
    expect(wrapper.get('iframe').element).not.toBe(frame.element)
    expect(wrapper.text()).not.toContain('旧答案')
    await button('原始源码').trigger('click')
    expect(wrapper.get('code').text()).toBe(source)
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.find('iframe').exists()).toBe(false)
    await button('复制').trigger('click')
    expect(copy).toHaveBeenCalledWith(source)
    await button('预览').trigger('click')
    expect(wrapper.find('iframe').exists()).toBe(true)
    expect(post).toHaveBeenCalledOnce()
  })

  it('sends a custom task once and omits burger checks', async () => {
    const { wrapper, button } = view()
    await flushPromises()
    await wrapper.get('[name="effect_prompt"]').setValue('mountains')
    await wrapper.get('[name="use_codex"]').setValue(true)
    await wrapper.get('[name="fingerprint_warmup"]').setValue(true)
    await button('开始测试').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledOnce()
    expect(post.mock.calls[0][1]).toEqual({ model_id: 'alias', mode: 'effect', effect_prompt: 'mountains', use_codex: true, fingerprint_warmup: true })
    expect(wrapper.find('[data-check="visible"]').exists()).toBe(false)
    expect(wrapper.find('iframe').exists()).toBe(true)
  })

  it('lists accounts on demand and rejects unsupported accounts', async () => {
    route.query = {}
    list.mockResolvedValue({ items: [account, { ...account, id: 3, name: 'Other', platform: 'grok' }], total: 2, pages: 1 })
    const { wrapper, button } = view()
    expect(button('开始测试').attributes()).toHaveProperty('disabled')
    await button('选择账号').trigger('click')
    await flushPromises()
    expect(button('Other').attributes()).toHaveProperty('disabled')
    await button('Example').trigger('click')
    await flushPromises()
    expect(replace).toHaveBeenCalledWith({ query: { account: '2' } })
    expect(getAvailableModels).toHaveBeenCalledWith(2)
    expect(wrapper.get('#effect-model').text()).toContain('alias')
    expect(post).not.toHaveBeenCalled()
  })

  it('aborts cancelled and superseded generations and discards late responses', async () => {
    let finish!: (reply: ReturnType<typeof response>) => void
    post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const { wrapper, button } = view()
    await flushPromises()
    await button('开始测试').trigger('click')
    await button('取消').trigger('click')
    expect(post.mock.calls[0][2].signal.aborted).toBe(true)
    expect(wrapper.text()).toContain('已取消测试')
    await button('开始测试').trigger('click')
    await flushPromises()
    finish(response('ignored'))
    await flushPromises()
    expect(wrapper.find('iframe').exists()).toBe(true)
    post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    await button('重新生成').trigger('click')
    wrapper.getComponent(Select).vm.$emit('update:modelValue', 'another')
    await flushPromises()
    expect(post.mock.calls[2][2].signal.aborted).toBe(true)
    finish(response())
    await flushPromises()
    expect(wrapper.find('iframe').exists()).toBe(false)
  })

  it('handles interrupted and malformed replies without rendering them', async () => {
    const { wrapper, button } = view()
    await flushPromises()
    post.mockResolvedValueOnce({ data: 'data: {"type":"test_start"}' })
    await button('开始测试').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('响应中断')
    post.mockResolvedValueOnce(response('<html>unfinished'))
    await button('开始测试').trigger('click')
    await flushPromises()
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('没有找到完整的 HTML')
    await button('原始源码').trigger('click')
    expect(wrapper.get('code').text()).toBe('<html>unfinished')
  })
})
