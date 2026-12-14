import { describe, expect, it } from 'vitest'
import { matchesAccountName } from '../accountSearch'

describe('matchesAccountName', () => {
  it.each([
    ['  ', true],
    ['PRO', true],
    ['pro   香港', true],
    ['pro 东京', false],
    ['东京, 香港 PRO，', true],
    ['东京，香港 beta', false],
    [' ,， ', false],
    ['%', false],
  ] as const)('matches %s', (query, expected) => {
    expect(matchesAccountName('香港-01-Pro', query)).toBe(expected)
  })
})
