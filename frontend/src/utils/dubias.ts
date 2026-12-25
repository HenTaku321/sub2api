import type { Account } from '@/types'
import type { DubiasContext, DubiasOptions, FingerprintResult } from '@/api/admin/dubias'

// Keep the on-screen report and clipboard output consistent.
export function fingerprintContextLabel(
  context: DubiasContext,
  t: (key: string, params: Record<string, string | number>) => string
) {
  const ns = 'admin.accounts.openai.fingerprint.'
  return context.source === 'sampled'
    ? t(ns + 'sampledContext', { count: context.fill_tokens ?? 0 })
    : t(ns + 'fallbackContext', {})
}

export function fingerprintRankingTitle(
  ranking: FingerprintResult,
  t: (key: string, params: Record<string, string | number>) => string
) {
  if (!ranking.results?.length) return ''
  const info = { family: ranking.family, date: ranking.built_at.slice(0, 10) }
  if (ranking.decision === 'partial') {
    return t('admin.accounts.openai.fingerprint.partial', { count: ranking.used_outputs, ...info })
  }
  return ranking.decision === 'scored' ? t('admin.accounts.openai.fingerprint.ranking', info) : ''
}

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
	const supportedTypes: Record<string, string[]> = {
		openai: ['oauth', 'setup-token', 'apikey'],
		anthropic: ['oauth', 'apikey'],
		gemini: ['oauth', 'apikey', 'service_account']
	}
	return supportedTypes[account.platform]?.includes(account.type) === true &&
		account.extra?.synthetic_ui_test !== true
}
