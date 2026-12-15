import { apiClient } from '../client'

export interface UpstreamErrorRule {
  id: string
  name: string
  enabled: boolean
  scope: 'global' | 'group' | 'account'
  scope_ids: number[]
  error_code: string
  keywords: string[]
  pattern: string
  action: 'switch' | 'return'
  max_switches: number
}

export type RuleMatch = Pick<UpstreamErrorRule, 'id' | 'name' | 'action' | 'max_switches'>

const path = '/admin/settings/upstream-error-rules'

export async function loadRules() {
  const { data } = await apiClient.get<{ rules: UpstreamErrorRule[] }>(path)
  return data.rules
}

export async function saveRules(rules: UpstreamErrorRule[]) {
  await apiClient.put(path, { rules })
}

export async function previewRules(
  rules: UpstreamErrorRule[],
  sample: { body: string; account_id?: number; group_id?: number }
) {
  const { data } = await apiClient.post<{ match: RuleMatch | null }>(path + '/test', {
    rules,
    status: 400,
    ...sample
  })
  return data.match
}
