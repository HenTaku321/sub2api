import { apiClient } from '../client'

export interface TelegramNotificationEvents {
  effect_success: boolean
  effect_failure: boolean
  success: boolean
  failure: boolean
  incomplete: boolean
  model_changed: boolean
  family_changed: boolean
  bank_changed: boolean
}

export interface TelegramNotificationOptions {
  enabled: boolean
  chat_id: string
  include_manual: boolean
  events: TelegramNotificationEvents
}

export interface TelegramNotificationSettings extends TelegramNotificationOptions {
  bot_token_configured: boolean
  encryption_key_configured: boolean
}

export interface TelegramNotificationUpdate extends TelegramNotificationOptions {
  bot_token?: string
  clear_bot_token?: boolean
}

const base = '/admin/notifications/telegram'

export const telegramNotificationsAPI = {
  get: async () => (await apiClient.get<TelegramNotificationSettings>(base)).data,
  save: (settings: TelegramNotificationUpdate) => apiClient.put(base, settings),
  test: (target: Pick<TelegramNotificationUpdate, 'chat_id' | 'bot_token'>) =>
    apiClient.post(base + '/test', target),
}
