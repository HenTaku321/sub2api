export function generateCodexSessionSeed(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
}

export function readCodexSessionMask(extra?: Record<string, unknown>) {
  const enabled = extra?.openai_codex_session_masking === true
  const raw = extra?.openai_codex_session_mask_seed
  const seed = typeof raw === 'string' ? raw.trim() : ''
  return { enabled, seed: seed || (enabled ? generateCodexSessionSeed() : '') }
}

export function writeCodexSessionMask(
  extra: Record<string, unknown>,
  settings: ReturnType<typeof readCodexSessionMask>
) {
  if (settings.enabled) {
    extra.openai_codex_session_masking = true
    extra.openai_codex_session_mask_seed = settings.seed.trim()
  } else {
    // Keep only a previously saved seed, not unsaved changes hidden by the toggle.
    delete extra.openai_codex_session_masking
  }
}
