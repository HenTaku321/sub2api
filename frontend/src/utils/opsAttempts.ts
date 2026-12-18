import type { OpsErrorLog, OpsUpstreamErrorEvent as Attempt } from '@/api/admin/ops'

export function lastAttempt(row: OpsErrorLog) {
  return row.attempts?.[row.attempts.length - 1]
}

export function remainingDelay(row: OpsErrorLog, now: number) {
  const last = lastAttempt(row)
  const plan = last?.decision
  if (row.outcome !== 'live' || !last?.at_unix_ms || !plan?.delay_ms || plan.next_account_id) return 0
  return Math.max(0, Math.ceil((last.at_unix_ms + plan.delay_ms - now) / 1000))
}

export function elapsedSeconds(row: OpsErrorLog, now: number) {
  // started_at_ms 是整条请求的起点。旧记录只有错误发生时间，不能据此推断总耗时。
  const start = row.attempts?.find(a => a.started_at_ms)?.started_at_ms
    || (row.outcome === 'live' ? Date.parse(row.created_at) : 0)
  const end = row.outcome === 'live' ? now : Date.parse(row.created_at)
  return start && end >= start ? ((end - start) / 1000).toFixed(1) + 's' : ''
}

export function matchesAttempt(a: Attempt, filters: { account?: number | null; status?: number | null; query?: string }) {
  const { account, status, query } = filters
  return !!(account || status != null || query) && (!account || account === a.account_id)
    && (status == null || status === a.upstream_status_code)
    && (!query || a.message?.toLowerCase().includes(query.toLowerCase()))
}

export function groupAttempts(events: Attempt[]) {
  const groups: { index: number; items: Attempt[]; last: Attempt }[] = []
  events.forEach((a, index) => {
    const group = groups[groups.length - 1]
    const prev = group?.last
    if (prev && prev.account_id === a.account_id && (a.account_id || a.account_name === prev.account_name)
        && prev.upstream_model === a.upstream_model && prev.upstream_status_code === a.upstream_status_code
        && prev.message === a.message && (a.message || prev.kind === a.kind)) {
      group.items.push(a)
      group.last = a
    } else groups.push({ index, items: [a], last: a })
  })
  return groups
}

export function accountChanges(row: OpsErrorLog) {
  const attempts = row.attempts || []
  let switches = 0
  attempts.forEach((a, i) => {
    const next = a.decision?.next_account_id || attempts[i + 1]?.account_id
    if (next && a.account_id && next !== a.account_id) switches++
  })
  return switches
}

export function mergeAttemptRows(live: OpsErrorLog[], history: OpsErrorLog[]) {
  const saved = new Set(history.map(row => row.attempt_trace_id).filter(Boolean))
  return [...live.filter(row => !saved.has(row.attempt_trace_id)), ...history]
}
