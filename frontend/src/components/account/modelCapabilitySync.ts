import { adminAPI } from '@/api/admin'

export function parseModelsDevForceMatchIDs(raw: string): string[] {
  return [...new Set(raw.split(/[\s,;]+/).filter(Boolean))]
}

function forcedModelIDs(extra?: Record<string, unknown>): Set<string> {
  const ids = extra?.models_dev_force_models
  if (!Array.isArray(ids)) return new Set()
  return new Set(ids.filter((id): id is string => typeof id === 'string').map(id => id.trim()).filter(Boolean))
}

export function modelsDevForceMatchChanged(previous?: Record<string, unknown>, next?: Record<string, unknown>): boolean {
  // Saving an old account also removes its account-wide override.
  if ((previous?.models_dev_force_match === true) !== (next?.models_dev_force_match === true)) return true
  const before = forcedModelIDs(previous)
  const after = forcedModelIDs(next)
  return before.size !== after.size || [...after].some(id => !before.has(id))
}

// The account is already saved. Refresh its capability snapshot without
// adding the discovered models to its whitelist or failing the save.
export async function syncModelCapabilitiesAfterSave(accountID: number): Promise<string | undefined> {
  try {
    const { warnings = [] } = await adminAPI.accounts.syncUpstreamModels(accountID)
    if (warnings.some(warning => warning.code === 'upstream_model_metadata_incomplete')) {
      return 'admin.accounts.syncUpstreamModelsMetadataIncomplete'
    }
    if (warnings.some(warning => warning.code === 'upstream_model_metadata_partial')) {
      return 'admin.accounts.syncUpstreamModelsMetadataPartial'
    }
  } catch {
    return 'admin.accounts.syncUpstreamModelsFailed'
  }
}
