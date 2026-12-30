import type { DubiasContext, DubiasOptions, FingerprintResult } from '@/api/admin/dubias'
export { supportsTextProbe as supportsDubias } from './textProbe'

// Keep the on-screen report and clipboard output consistent.
export function fingerprintContextLabel(
  context: DubiasContext,
  t: (key: string, params: Record<string, string | number>) => string
) {
  const ns = 'admin.accounts.openai.fingerprint.'
  if (context.source === 'sampled') return t(ns + 'sampledContext', { count: context.fill_tokens ?? 0 })
  if (!context.reason) return t(ns + 'fallbackContext', {}) // Older reports have no reason.
  return t(ns + 'fallbackReason', { reason: t('admin.accounts.dubias.templateReasons.' + context.reason, {}) })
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
    ...(plan?.effect_prompt != null ? { effect_prompt: plan.effect_prompt } : {}),
    cron_expression: plan?.cron_expression ?? '0 0 * * *',
    max_results: plan?.max_results ?? 100,
    enabled: plan?.enabled ?? true,
    use_codex: plan?.use_codex ?? true,
    fingerprint_warmup: plan?.fingerprint_warmup ?? false,
    fingerprint_concurrent: plan?.fingerprint_concurrent ?? false
  }
}
