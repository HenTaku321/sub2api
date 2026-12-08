import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import HelpTooltip from '../HelpTooltip.vue'
import RequestTrafficCell from '../RequestTrafficCell.vue'
import { formatTrafficBytes } from '@/utils/traffic'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

function getTooltip() {
  return document.body.querySelector<HTMLDivElement>('[role="tooltip"]')!
}

describe('request traffic', () => {
  it('distinguishes old records from measured zeros in the list and tooltip', () => {
    const old = mount(RequestTrafficCell, { props: { row: {} } })
    expect(old.text().match(/—/g)).toHaveLength(2)
    expect(getTooltip().textContent?.match(/—/g)).toHaveLength(2)
    old.unmount()

    const measured = mount(RequestTrafficCell, {
      props: {
        row: { client_received_bytes: 0, client_sent_bytes: 1000, upstream_received_bytes: 0, upstream_sent_bytes: 0 }
      }
    })
    expect(measured.text()).toContain('0 B')
    expect(measured.text()).toContain('1.00 KB')
    expect([...getTooltip().querySelectorAll('dd')].map(cell => cell.textContent)).toEqual(['0 B', '0 B'])
  })

  it('shows client upload and download by default and upstream directions only on hover', async () => {
    const wrapper = mount(RequestTrafficCell, {
      props: {
        row: { client_received_bytes: 1000, client_sent_bytes: 2000, upstream_received_bytes: 3000, upstream_sent_bytes: 4000 }
      }
    })
    expect(wrapper.findAll('dt').map(cell => cell.text())).toEqual(['traffic.upload', 'traffic.download'])
    expect(wrapper.findAll('dd').map(cell => cell.text())).toEqual(['1.00 KB', '2.00 KB'])
    expect(wrapper.text()).not.toContain('traffic.upstreamShort')
    expect(wrapper.text()).not.toContain('3.00 KB')
    expect(wrapper.text()).not.toContain('4.00 KB')

    const tooltip = getTooltip()
    expect(tooltip.style.display).toBe('none')
    await wrapper.getComponent(HelpTooltip).trigger('mouseenter')
    expect(tooltip.style.display).not.toBe('none')
    expect([...tooltip.querySelectorAll('dt')].map(cell => cell.textContent?.trim())).toEqual([
      'traffic.upstreamSent', 'traffic.upstreamReceived'
    ])
    expect([...tooltip.querySelectorAll('dd')].map(cell => cell.textContent)).toEqual(['4.00 KB', '3.00 KB'])
    await wrapper.getComponent(HelpTooltip).trigger('mouseleave')
    expect(tooltip.style.display).toBe('none')
  })

  it('formats decimal units and rejects invalid counters', () => {
    expect(formatTrafficBytes(1e6)).toBe('1.00 MB')
    for (const value of [undefined, null, -1, NaN, Infinity]) {
      expect(formatTrafficBytes(value)).toBe('—')
    }
  })
})
