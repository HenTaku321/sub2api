import { apiClient } from '../client'

export interface UpstreamErrorRule {
  id: string
  name: string
  enabled: boolean
  scope: 'global' | 'group' | 'account'
  scope_ids: number[]
  status_codes?: number[]
  error_code: string
  keywords: string[]
  pattern: string
  action: 'switch' | 'return'
  max_switches: number
}

export type RuleMatch = Pick<UpstreamErrorRule, 'id' | 'name' | 'action' | 'max_switches'> & {
  source: 'built_in' | 'custom'
}

export type BuiltInRule = Pick<UpstreamErrorRule, 'id' | 'name' | 'enabled' | 'max_switches'>
export type RulePath = 'responses' | 'passthrough' | 'chat' | 'messages' | 'images' | 'embeddings'
export interface RuleConfiguration {
  rules: UpstreamErrorRule[]
  built_in_rules: Omit<BuiltInRule, 'name'>[]
}

const path = '/admin/settings/upstream-error-rules'

export async function loadRules() {
  const { data } = await apiClient.get<{ rules: UpstreamErrorRule[]; built_in_rules: BuiltInRule[] }>(path)
  return data
}

export async function saveRules(config: RuleConfiguration) {
  await apiClient.put(path, config)
}

export async function previewRules(
  config: RuleConfiguration,
  sample: { status: number; path: RulePath; body: string; account_id?: number; group_id?: number }
) {
  const { data } = await apiClient.post<{ match: RuleMatch | null; requires_account_state: boolean }>(
    path + '/test', { ...config, ...sample }
  )
  return data
}
