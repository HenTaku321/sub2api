import type { Account } from '@/types'

export function supportsDubias(account: Pick<Account, 'platform' | 'type' | 'extra'>) {
  return account.platform === 'openai' && ['oauth', 'setup-token', 'apikey'].includes(account.type)
    && account.extra?.synthetic_ui_test !== true
}
