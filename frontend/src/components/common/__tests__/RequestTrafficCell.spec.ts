import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import RequestTrafficCell from '../RequestTrafficCell.vue'
import { formatTrafficBytes } from '@/utils/traffic'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('request traffic', () => {
  it('distinguishes old records from measured zeros', () => {
    const old = mount(RequestTrafficCell, { props: { row: {} } })
    expect(old.text().match(/—/g)).toHaveLength(4)
    const measured = mount(RequestTrafficCell, {
      props: {
        row: { client_received_bytes: 0, client_sent_bytes: 1000, upstream_received_bytes: 2000, upstream_sent_bytes: 3000 }
      }
    })
    expect(measured.text()).toContain('0 B')
    expect(measured.text()).toContain('1.00 KB')
    expect(measured.text()).toContain('2.00 KB')
    expect(measured.text()).toContain('3.00 KB')
  })

  it('formats decimal units and rejects invalid counters', () => {
    expect(formatTrafficBytes(1e6)).toBe('1.00 MB')
    for (const value of [undefined, null, -1, NaN, Infinity]) {
      expect(formatTrafficBytes(value)).toBe('—')
    }
  })
})
