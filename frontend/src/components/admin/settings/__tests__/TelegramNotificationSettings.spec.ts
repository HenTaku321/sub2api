import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TelegramNotificationSettings from '../TelegramNotificationSettings.vue'

const { get, save, test, showSuccess } = vi.hoisted(() => ({
  get: vi.fn(), save: vi.fn(), test: vi.fn(), showSuccess: vi.fn(),
}))

vi.mock('@/api/admin/notifications', () => ({ telegramNotificationsAPI: { get, save, test } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess }) }))

function mountSettings() {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  return mount(TelegramNotificationSettings, { global: { plugins: [i18n] } })
}

describe('TelegramNotificationSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    get.mockResolvedValue({
      enabled: false,
      chat_id: '-1001',
      include_manual: true,
      events: { success: false, failure: true, incomplete: false, model_changed: true, family_changed: true, bank_changed: false },
      bot_token_configured: true,
      encryption_key_configured: true,
    })
    save.mockResolvedValue(undefined)
    test.mockResolvedValue(undefined)
  })

  it('tests unsaved credentials and saves only after an explicit click', async () => {
    const wrapper = mountSettings()
    await flushPromises()

    const token = wrapper.get<HTMLInputElement>('[name="bot_token"]')
    expect(token.element.type).toBe('password')
    expect(token.element.value).toBe('')
    await token.setValue('123:unsaved-token')
    await wrapper.get('[name="chat_id"]').setValue('@new_channel')
    await wrapper.findAll('button').find((button) => button.text().includes('发送测试消息'))!.trigger('click')
    await flushPromises()

    expect(test).toHaveBeenCalledWith({ chat_id: '@new_channel', bot_token: '123:unsaved-token' })
    expect(save).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('设置尚未保存')

    await wrapper.get('[name="enabled"]').setValue(true)
    await wrapper.get('[name="success"]').setValue(true)
    await wrapper.get('[name="effect_failure"]').setValue(true)
    await wrapper.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()

    expect(save).toHaveBeenCalledWith({
      enabled: true,
      chat_id: '@new_channel',
      include_manual: true,
      events: { success: true, failure: true, incomplete: false, model_changed: true, family_changed: true, bank_changed: false, effect_failure: true },
      bot_token: '123:unsaved-token',
      clear_bot_token: false,
    })
    expect(showSuccess).toHaveBeenCalledOnce()
    expect(token.element.value).toBe('')
    wrapper.unmount()
  })

  it('requires a configured encryption key to save a new token while allowing a test', async () => {
    get.mockResolvedValueOnce({
      enabled: false,
      chat_id: '',
      include_manual: true,
      events: { success: false, failure: false, incomplete: false, model_changed: false, family_changed: false, bank_changed: false },
      bot_token_configured: false,
      encryption_key_configured: false,
    })
    const wrapper = mountSettings()
    await flushPromises()
    await wrapper.get('[name="chat_id"]').setValue('12345')
    await wrapper.get('[name="bot_token"]').setValue('123:token')

    const saveButton = wrapper.findAll('button').find((button) => button.text() === '保存')!
    expect(saveButton.attributes('disabled')).toBeDefined()
    await wrapper.findAll('button').find((button) => button.text().includes('发送测试消息'))!.trigger('click')
    await flushPromises()
    expect(test).toHaveBeenCalledWith({ chat_id: '12345', bot_token: '123:token' })
    expect(save).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
