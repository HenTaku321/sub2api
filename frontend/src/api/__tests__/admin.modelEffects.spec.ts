import { describe, expect, it, vi } from 'vitest'
import { generateModelEffect, InvalidEffectResponse, parseEffectResponse } from '../admin/modelEffects'

const { post } = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { post } }))

const event = {
  type: 'effect_result',
  model: 'mapped',
  text: '<html>\n<body>飞行</body></html>',
  data: { probe_id: 'abcdefghijklmnop', elapsed_ms: 0 }
}
const frame = (value: unknown) => 'data: ' + JSON.stringify(value) + '\r\n\r\n'
const complete = frame({ type: 'test_complete', success: true })

describe('model effect API', () => {
  it('requests only a model and the fixed scenario, and waits for terminal success', async () => {
    const signal = new AbortController().signal
    post.mockResolvedValueOnce({ data: frame({ type: 'test_start' }) + ': keep-alive\n\n' + frame(event) + complete })
    await expect(generateModelEffect(8, 'alias', signal)).resolves.toEqual({
      source: event.text, model: 'mapped', probeId: event.data.probe_id, elapsedMs: 0
    })
    expect(post).toHaveBeenCalledWith('/admin/accounts/8/test', { mode: 'effect', model_id: 'alias' },
      expect.objectContaining({ signal, responseType: 'text' }))
  })

  it('does not swallow cancellation or accept a partial result after upstream errors', async () => {
    const aborted = new DOMException('cancelled', 'AbortError')
    post.mockRejectedValueOnce(aborted)
    await expect(generateModelEffect(8, 'alias', AbortSignal.abort())).rejects.toBe(aborted)
    expect(() => parseEffectResponse(frame(event) + frame({ type: 'error', error: 'upstream failed' }) + complete))
      .toThrow('upstream failed')
  })

  it('rejects broken streams, invalid metadata and oversized unicode output', () => {
    for (const data of [
      '', 'data: {', complete, frame(event), frame(event) + frame(event) + complete,
      frame(event) + frame({ type: 'test_complete', success: false }),
      frame({ ...event, text: ' ' }) + complete,
      frame({ ...event, text: '汉'.repeat(22000) }) + complete,
      frame({ ...event, data: { ...event.data, probe_id: '' } }) + complete,
      frame({ ...event, data: { ...event.data, elapsed_ms: -1 } }) + complete
    ]) {
      expect(() => parseEffectResponse(data)).toThrow(InvalidEffectResponse)
    }
  })
})
