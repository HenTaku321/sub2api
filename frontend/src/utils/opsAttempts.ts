import type { OpsErrorLog, OpsUpstreamErrorEvent as Attempt } from '@/api/admin/ops'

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
