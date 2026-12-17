import type { Account } from '@/types'
import type { DubiasOptions } from '@/api/admin/dubias'

export function dubiasOptions(plan?: DubiasOptions): DubiasOptions {
  return {
    cron_expression: plan?.cron_expression ?? '0 0 * * *',
    max_results: plan?.max_results ?? 100,
    enabled: plan?.enabled ?? true,
    use_codex: plan?.use_codex ?? true,
    fingerprint_warmup: plan?.fingerprint_warmup ?? false,
    fingerprint_concurrent: plan?.fingerprint_concurrent ?? false
  }
}

export function supportsDubias(account: Pick<Account, 'platform' | 'type' | 'extra'>) {
  return account.platform === 'openai' && ['oauth', 'setup-token', 'apikey'].includes(account.type)
    && account.extra?.synthetic_ui_test !== true
}
