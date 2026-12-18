import { describe, expect, it } from 'vitest'
import { accountChanges, groupAttempts, mergeAttemptRows } from '../opsAttempts'
import type { OpsErrorLog } from '@/api/admin/ops'

describe('attempt timeline', () => {
  it('merges adjacent attempts only, without hiding a 429 or changed model', () => {
    const events = [403,403,403,403,403,403,429,403,403,403,403].map(code => ({ account_id: 861, upstream_status_code: code, message: 'denied', upstream_model: 'a' }))
    const groups = groupAttempts([...events, { ...events[0], upstream_model: 'b' }])
    expect(groups.map(g => g.items.length)).toEqual([6, 1, 4, 1])
    expect(groups[1].last.upstream_status_code).toBe(429)
  })
  it('ignores a planned switch and replaces live rows by trace, never request ID', () => {
    const row = { request_id: 'same', attempt_trace_id: 'a', attempts: [{ account_id: 1, decision: { action: 'switch' } }] } as OpsErrorLog
    expect(accountChanges(row)).toBe(0)
    const other = { ...row, attempt_trace_id: 'b' }
    const history = { ...row, id: 99 }
    expect(mergeAttemptRows([row, other], [history])).toEqual([other, history])
    expect(accountChanges({ ...row, attempts: [{ account_id: 1, decision: { action: 'switch', next_account_id: 2 } }] })).toBe(1)
  })
})
