import { describe, expect, it } from 'vitest'
import { supportsDubias } from '../dubias'

describe('supportsDubias', () => {
  it.each([
    ['openai', 'oauth', true],
    ['openai', 'setup-token', true],
    ['openai', 'apikey', true],
    ['anthropic', 'oauth', true],
    ['anthropic', 'apikey', true],
    ['deepseek', 'apikey', true],
    ['gemini', 'oauth', true],
    ['gemini', 'apikey', true],
    ['gemini', 'service_account', true],
    ['grok', 'apikey', false],
    ['anthropic', 'service_account', false],
    ['deepseek', 'oauth', false],
    ['gemini', 'setup-token', false]
  ] as const)('%s/%s support is %s', (platform, type, expected) => {
    expect(supportsDubias({ platform, type, extra: {} } as any)).toBe(expected)
  })

  it('excludes synthetic UI test accounts on supported platforms', () => {
    expect(supportsDubias({ platform: 'deepseek', type: 'apikey', extra: { synthetic_ui_test: true } } as any)).toBe(false)
  })
})
