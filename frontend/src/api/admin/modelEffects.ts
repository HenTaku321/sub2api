import { apiClient } from '../client'
import type { DubiasContext } from './dubias'

export interface ModelEffectResult {
  model: string
  probeId: string
  elapsedMs: number
  context?: DubiasContext
  source: string
}

export class InvalidEffectResponse extends Error {}

// The server writes one JSON line per SSE event, interspersed with heartbeats.
// Never render a result if the stream broke before the terminal success event.
export function parseEffectResponse(stream: string): ModelEffectResult {
  let result: ModelEffectResult | undefined
  let context: DubiasContext | undefined
  for (const line of stream.split('\n')) {
    if (!line.startsWith('data:')) continue
    let event
    try {
      event = JSON.parse(line.slice(5))
    } catch {
      throw new InvalidEffectResponse()
    }
    if (event?.type === 'error' && typeof event.error === 'string') {
      throw new Error(event.error.slice(0, 512))
    }
    if (event?.type === 'effect_context') context = event.data
    if (event?.type === 'effect_result') {
      const data = event.data
      if (result || typeof event.text !== 'string' || !event.text.trim() ||
          new TextEncoder().encode(event.text).length > 64 * 1024 ||
          typeof event.model !== 'string' || !event.model ||
          typeof data?.probe_id !== 'string' || !/^[a-z]{16}$/.test(data.probe_id) ||
          !Number.isFinite(data.elapsed_ms) || data.elapsed_ms < 0) {
        throw new InvalidEffectResponse()
      }
      result = {
        model: event.model,
        context,
        probeId: data.probe_id,
        elapsedMs: data.elapsed_ms,
        source: event.text
      }
    }
    if (event?.type === 'test_complete') {
      if (!result || event.success !== true) throw new InvalidEffectResponse()
      return result
    }
  }
  throw new InvalidEffectResponse()
}

export async function generateModelEffect(account: number, model: string, signal: AbortSignal,
  options?: { effect_prompt: string; use_codex: boolean; fingerprint_warmup: boolean }) {
  const { data } = await apiClient.post<string>(
    `/admin/accounts/${account}/test`,
    { model_id: model, mode: 'effect', ...options },
    { responseType: 'text', timeout: 190_000, signal }
  )
  return parseEffectResponse(data)
}
