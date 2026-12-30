import type { Account } from '@/types'

const supportedTypes: Record<string, readonly string[]> = {
  openai: ['oauth', 'setup-token', 'apikey'],
  anthropic: ['oauth', 'apikey'],
  deepseek: ['apikey'],
  gemini: ['oauth', 'apikey', 'service_account']
}

export function supportsTextProbe(account: Pick<Account, 'platform' | 'type' | 'extra'>) {
  return supportedTypes[account.platform]?.includes(account.type) === true &&
    account.extra?.synthetic_ui_test !== true
}

// The backend also checks the mapped model before sending a request.
export function isEffectTextModel(id: string) {
  return !!id.trim() && !id.includes('*') &&
    !/(^|[-_/.:])(image|imagen|dall-e|sora|veo|video|audio|tts|whisper|transcribe|realtime|embedding|embeddings|moderation)([-_/.:0-9]|$)/i.test(id.trim())
}
