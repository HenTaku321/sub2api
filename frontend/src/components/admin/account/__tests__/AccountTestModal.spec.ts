import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountTestModal from '../AccountTestModal.vue'

const { getAvailableModels, copyToClipboard } = vi.hoisted(() => ({
  getAvailableModels: vi.fn(),
  copyToClipboard: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getAvailableModels
    }
  }
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  const messages: Record<string, string> = {
    'admin.accounts.imagePromptDefault': 'Generate a cute orange cat astronaut sticker on a clean pastel background.'
  }
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string | number>) => {
        if (key === 'admin.accounts.imageReceived' && params?.count) {
          return `received-${params.count}`
        }
        if (key === 'admin.accounts.imagePreviewAlt' && params?.index) {
          return `test-image-${params.index}`
        }
        if (key.startsWith('admin.accounts.openai.fingerprint.') && params) {
          return [key, ...Object.values(params)].join(' ')
        }
        return messages[key] || key
      }
    })
  }
})

function createStreamResponse(lines: string[]) {
  const encoder = new TextEncoder()
  const chunks = lines.map((line) => encoder.encode(line))
  let index = 0

  return {
    ok: true,
    body: {
      getReader: () => ({
        read: vi.fn().mockImplementation(async () => {
          if (index < chunks.length) {
            return { done: false, value: chunks[index++] }
          }
          return { done: true, value: undefined }
        })
      })
    }
  } as Response
}

function mountModal(account: Record<string, unknown> = {
  id: 42,
  name: 'Gemini Image Test',
  platform: 'gemini',
  type: 'apikey',
  status: 'active'
}) {
  return mount(AccountTestModal, {
    props: {
      show: false,
      account
    } as any,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<div class="select-stub"></div>' },
        TextArea: {
          props: ['modelValue'],
          emits: ['update:modelValue'],
          template: '<textarea class="textarea-stub" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />'
        },
        Icon: true
      }
    }
  })
}

describe('AccountTestModal', () => {
  beforeEach(() => {
    getAvailableModels.mockResolvedValue([
      { id: 'gemini-2.0-flash', display_name: 'Gemini 2.0 Flash' },
      { id: 'gemini-2.5-flash-image', display_name: 'Gemini 2.5 Flash Image' },
      { id: 'gemini-3.1-flash-image', display_name: 'Gemini 3.1 Flash Image' }
    ])
    copyToClipboard.mockReset()
    Object.defineProperty(globalThis, 'localStorage', {
      value: {
        getItem: vi.fn((key: string) => (key === 'auth_token' ? 'test-token' : null)),
        setItem: vi.fn(),
        removeItem: vi.fn(),
        clear: vi.fn()
      },
      configurable: true
    })
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"gemini-2.5-flash-image"}\n',
        'data: {"type":"image","image_url":"data:image/png;base64,QUJD","mime_type":"image/png"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('gemini 图片模型测试会携带提示词并渲染图片预览', async () => {
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()

    const promptInput = wrapper.find('textarea.textarea-stub')
    expect(promptInput.exists()).toBe(true)
    await promptInput.setValue('draw a tiny orange cat astronaut')

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'gemini-3.1-flash-image',
      prompt: 'draw a tiny orange cat astronaut'
    })

    const preview = wrapper.find('img[alt="test-image-1"]')
    expect(preview.exists()).toBe(true)
    expect(preview.attributes('src')).toBe('data:image/png;base64,QUJD')
  })

  it('grok 账号测试默认选择 Grok 模型', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'grok-4.3', display_name: 'Grok 4.3' },
      { id: 'grok-build-0.1', display_name: 'Grok Build 0.1' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"grok-4.3"}\n',
        'data: {"type":"content","text":"ok"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 13,
      name: 'Grok Account',
      platform: 'grok',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'grok-4.3',
      prompt: '',
      mode: 'text'
    })
  })

  it('OpenAI 文本测试逐次读取消息，Codex 开关只影响当前弹窗的测试', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-5.4' }])
    global.fetch = vi.fn().mockImplementation(async () => createStreamResponse([
      'data: {"type":"test_start","model":"gpt-5.4"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    const account = { id: 42, name: 'Test', platform: 'openai', type: 'apikey' }
    const wrapper = mountModal(account)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    const toggle = wrapper.get('[role="switch"]')
    const input = wrapper.get<HTMLTextAreaElement>('textarea')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await input.setValue('  第一条消息  ')
    await vm.startTest()
    await flushPromises()
    expect(wrapper.text()).not.toContain('第一条消息')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await input.setValue('第二条\n消息')
    await vm.startTest()
    await input.setValue('   ')
    await vm.startTest()
    expect(vi.mocked(global.fetch).mock.calls.map(([, req]) => JSON.parse(req!.body as string))).toEqual([
      { model_id: 'gpt-5.4', mode: 'default', prompt: '第一条消息', use_codex: true },
      { model_id: 'gpt-5.4', mode: 'default', prompt: '第二条\n消息' },
      { model_id: 'gpt-5.4', mode: 'default', prompt: '' }
    ])
    await input.setValue('仅限原账号')
    await wrapper.setProps({ account: { ...account, id: 43 } as any })
    await flushPromises()
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('')
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    wrapper.unmount()
  })

  it('切换生图和文本模型时清空上一种模式的消息，生图不发送 Codex 选项', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-5.4' }, { id: 'gpt-image-2' }])
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'apikey' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    await wrapper.get('textarea').setValue('文本消息')
    await wrapper.get('[role="switch"]').trigger('click')
    vm.selectedModelId = 'gpt-image-2'
    await flushPromises()
    expect(wrapper.find('[role="switch"]').exists()).toBe(false)
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('')
    await wrapper.get('textarea').setValue('draw a cat')
    await vm.startTest()
    expect(JSON.parse(vi.mocked(global.fetch).mock.calls[0][1]!.body as string)).toEqual({
      model_id: 'gpt-image-2', mode: 'default', prompt: 'draw a cat'
    })
    vm.selectedModelId = 'gpt-5.4'
    await flushPromises()
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('')
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('false')
    wrapper.unmount()
  })

  it('OpenAI Compact 探测会携带 compact 测试模式', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'gpt-5.4', display_name: 'GPT-5.4' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 42,
      name: 'OpenAI OAuth',
      platform: 'openai',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()

    await wrapper.get('textarea').setValue('仅用于常规请求')
    await wrapper.get('[role="switch"]').trigger('click')
    ;(wrapper.vm as any).testMode = 'compact'
    await flushPromises()
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(wrapper.find('[role="switch"]').exists()).toBe(false)
    await (wrapper.vm as any).startTest()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'gpt-5.4',
      prompt: '',
      mode: 'compact'
    })
  })

  it('模型指纹仅在点击开始后发送，显示每轮缓存、候选分歧与综合排名', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-5.4', display_name: 'GPT-5.4' }])
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"test_start","model":"gpt-5.4"}\n',
      'data: {"type":"fingerprint_progress","data":{"sample":0}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":0,"input_tokens":1440,"cached_tokens":null}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":1,"cached_tokens":0,"input_tokens":1600,"candidate":"DeepSeek V4","family":"DeepSeek"}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":2,"cached_tokens":1408,"input_tokens":1610,"candidate":"GPT-5.4","family":"GPT"}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":3,"candidate":"GPT-5.4","family":"GPT"}}\n',
      'data: {"type":"fingerprint_result","data":{"decision":"scored","family":"GPT","built_at":"2026-12-11T00:00:00Z",',
      '"results":[{"display_name":"GPT-5.4","probability":0.84},{"display_name":"GPT-5.5","probability":0.1},{"display_name":"DeepSeek V4","probability":0.06}]}}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'apikey' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.testMode).toBe('default')
    expect(vm.openAITestModeOptions.map((option: {value: string}) => option.value)).toContain('fingerprint')
    await wrapper.get('textarea').setValue('仅用于常规请求')
    vm.testMode = 'fingerprint'
    await flushPromises()
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(vm.testPrompt).toBe('')
    const warmup = wrapper.get<HTMLInputElement>('[name="fingerprint_warmup"]')
    const concurrent = wrapper.get<HTMLInputElement>('[name="fingerprint_concurrent"]')
    expect(warmup.element.checked).toBe(true)
    expect(concurrent.element.checked).toBe(true)
    expect(wrapper.text()).toContain('fingerprint.cost 4')
    await concurrent.setValue(false)
    expect(global.fetch).not.toHaveBeenCalled()
    await vm.startTest()
    await flushPromises()
    expect(global.fetch).toHaveBeenCalledTimes(1)
    expect(JSON.parse((global.fetch as any).mock.calls[0][1].body)).toEqual({
      mode: 'fingerprint', model_id: 'gpt-5.4', prompt: '', use_codex: true, fingerprint_warmup: true
    })
    expect(wrapper.text()).toContain('dubias.cache admin.accounts.openai.fingerprint.missing')
    expect(wrapper.text()).toContain('dubias.cache 0')
    expect(wrapper.text()).toContain('dubias.cache 1408')
    expect(wrapper.text()).toContain('fingerprint.disagreement')
    expect(wrapper.text()).toContain('fingerprint.ranking GPT 2026-12-11')
    expect(wrapper.text()).toContain('1. GPT-5.4')
    expect(wrapper.text()).toContain('84.00%')
    expect(wrapper.text()).toContain('3. DeepSeek V4')
    expect(wrapper.text()).toContain('6.00%')
    expect(wrapper.text()).not.toContain('admin.accounts.testCompleted')
    vm.selectedModelId = 'gpt-image-2'
    await flushPromises()
    expect(vm.testMode).toBe('default')
    expect(vm.openAITestModeOptions.map((option: {value: string}) => option.value)).not.toContain('fingerprint')
    expect(wrapper.text()).not.toContain('84.00%')
  })

  it('Dubias 入口默认勾选前置对话和并发采样，并发进度按完成数更新', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-image-2' }, { id: 'gpt-5.4' }])
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'apikey' })
    await wrapper.setProps({ show: true, fingerprintOnly: true })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.testMode).toBe('fingerprint')
    expect(vm.selectedModelId).toBe('gpt-5.4')
    expect(vm.modelOptionsForMode).toHaveLength(1)
    expect(wrapper.findAll('.select-stub')).toHaveLength(1)
    expect(global.fetch).not.toHaveBeenCalled()
    const warmup = wrapper.get<HTMLInputElement>('[name="fingerprint_warmup"]')
    const concurrent = wrapper.get<HTMLInputElement>('[name="fingerprint_concurrent"]')
    const toggle = wrapper.get('[role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(warmup.element.checked).toBe(true)
    expect(concurrent.element.checked).toBe(true)
    const response = createStreamResponse([
      'data: {"type":"fingerprint_sample","data":{"sample":0}}\n',
      'data: {"type":"fingerprint_progress","data":{"sample":3}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":3}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":1}}\n'
    ])
    const reader = response.body!.getReader()
    let finish!: () => void
    const pending = new Promise(resolve => { finish = () => resolve({ done: true }) })
    const read = vi.fn(async () => {
      const chunk = await reader.read()
      return chunk.done ? pending : chunk
    })
    global.fetch = vi.fn().mockResolvedValue({ ok: true, body: { getReader: () => ({ read }) } })
    const run = vm.startTest()
    await flushPromises()
    expect(JSON.parse((global.fetch as any).mock.calls[0][1].body)).toEqual({
      model_id: 'gpt-5.4', mode: 'fingerprint', prompt: '', use_codex: true, fingerprint_warmup: true, fingerprint_concurrent: true
    })
    expect(wrapper.text()).toContain('fingerprint.progress 2')
    expect(concurrent.attributes('disabled')).toBeDefined()
    expect(toggle.attributes('disabled')).toBeDefined()
    await wrapper.setProps({ show: false })
    finish()
    await run
    await wrapper.setProps({ show: true, fingerprintOnly: false })
    await flushPromises()
    expect(vm.testMode).toBe('default')
    expect(wrapper.find('input[type="checkbox"]').exists()).toBe(false)
    expect(vm.selectedModelId).toBe('gpt-image-2')
    expect(wrapper.find('[role="switch"]').exists()).toBe(false)
    vm.selectedModelId = 'gpt-5.4'
    await flushPromises()
    expect(wrapper.get('[role="switch"]').attributes('aria-checked')).toBe('true')
    wrapper.unmount()
  })

  it('Dubias 只有图片模型时禁止开始检测', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-image-2' }])
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'apikey' })
    await wrapper.setProps({ show: true, fingerprintOnly: true })
    await flushPromises()
    expect(wrapper.text()).toContain('fingerprint.noModels')
    await (wrapper.vm as any).startTest()
    expect(global.fetch).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('未开启前置对话时仅测试指纹，样本不足不显示排名，断流允许重试', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-5.4', display_name: 'GPT-5.4' }])
    global.fetch = vi.fn()
      .mockResolvedValueOnce(createStreamResponse([
        'data: {"type":"fingerprint_result","data":{"decision":"unscorable","results":[],"used_outputs":2}}\n',
        'data: {"type":"test_complete","success":true}\n'
      ]))
      .mockResolvedValueOnce(createStreamResponse(['data: {"type":"fingerprint_progress","data":{"sample":1}}\n']))
      .mockResolvedValueOnce(createStreamResponse(['data: {"type":"test_complete","success":true}\n']))
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'oauth' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.testMode = 'fingerprint'
    await flushPromises()
    const warmup = wrapper.get('[name="fingerprint_warmup"]')
    const concurrent = wrapper.get('[name="fingerprint_concurrent"]')
    await warmup.setValue(false)
    await concurrent.setValue(false)
    expect(wrapper.text()).toContain('fingerprint.cost 3')
    await vm.startTest()
    await flushPromises()
    expect(JSON.parse((global.fetch as any).mock.calls[0][1].body)).toEqual({
      mode: 'fingerprint', model_id: 'gpt-5.4', prompt: '', use_codex: true
    })
    expect(wrapper.text()).toContain('fingerprint.insufficient 2')
    expect(wrapper.text()).not.toContain('fingerprint.ranking')
    await vm.startTest()
    await flushPromises()
    expect(wrapper.text()).toContain('fingerprint.interrupted')
    expect(vm.canStartTest).toBe(true)
    // 旧后端把未知模式当成普通测活，不能误报指纹已完成。
    await vm.startTest()
    await flushPromises()
    expect(vm.status).toBe('error')
    expect(wrapper.text()).toContain('fingerprint.interrupted')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, fingerprintOnly: true })
    await flushPromises()
    expect(wrapper.findAll<HTMLInputElement>('input[type="checkbox"]').map(box => box.element.checked)).toEqual([true, true])
    wrapper.unmount()
  })
  it('keeps samples and copies structured errors including the last unterminated SSE frame', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'gpt-5.4' }])
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"fingerprint_sample","data":{"sample":2,"candidate":"second"}}\n',
      'data: {"type":"fingerprint_sample","data":{"sample":1,"candidate":"first"}}\n',
      'data: {"type":"error","error":"HTTP 429","data":{"sample":3,"stage":"http","completed":2,"code":"rate_limit","request_id":"req_test","retry_after":"32","elapsed_ms":120}}'
    ]))
    const wrapper = mountModal({ id: 42, name: 'Test', platform: 'openai', type: 'apikey' })
    await wrapper.setProps({ show: true, fingerprintOnly: true })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.startTest()
    await flushPromises()
    expect(wrapper.text().indexOf('first')).toBeLessThan(wrapper.text().indexOf('second'))
    expect(wrapper.text()).toContain('rate_limit')
    expect(wrapper.text()).toContain('req_test')
    vm.copyOutput()
    expect(copyToClipboard.mock.calls[0][0]).toContain('HTTP 429')
    expect(copyToClipboard.mock.calls[0][0]).toContain('retry_after')
    wrapper.unmount()
  })
})
