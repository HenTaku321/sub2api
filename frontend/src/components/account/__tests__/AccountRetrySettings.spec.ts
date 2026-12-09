import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import AccountRetrySettings from '../AccountRetrySettings.vue'
import { loadAccountRetrySettings } from '@/utils/accountRetry'

function render() {
  const wrapper = mount(AccountRetrySettings, {
    props: { modelValue: { ...loadAccountRetrySettings(), enabled: true }, poolMode: false,
      'onUpdate:modelValue': value => { void wrapper.setProps({ modelValue: value }) } },
    global: { plugins: [createI18n({ legacy: false, missingWarn: false, fallbackWarn: false, messages: {} })] }
  })
  return wrapper
}
describe('AccountRetrySettings', () => {
  it('edits hours, minutes and seconds and restores externally loaded values', async () => {
    const wrapper = render()
    const numbers = wrapper.findAll('input[type="number"]')
    await numbers[1].setValue(1)
    await numbers[2].setValue(2)
    await numbers[3].setValue(3)
    expect(wrapper.props('modelValue').intervalSeconds).toBe(3723)
    await wrapper.setProps({ modelValue: { ...wrapper.props('modelValue'), intervalSeconds: 600 } })
    expect((numbers[1].element as HTMLInputElement).value).toBe('0')
    expect((numbers[2].element as HTMLInputElement).value).toBe('10')
    await wrapper.get('input[type="checkbox"]').setValue(false)
    expect(wrapper.findAll('input[type="number"]')).toHaveLength(0)
    await wrapper.get('input[type="checkbox"]').setValue(true)
    expect(wrapper.props('modelValue').intervalSeconds).toBe(600)
  })
  it('rejects an invalid displayed unit instead of silently saving the old duration', async () => {
    const wrapper = render()
    const minutes = wrapper.findAll('input[type="number"]')[2]
    await minutes.setValue(60)
    expect(Number.isNaN(wrapper.props('modelValue').intervalSeconds)).toBe(true)
    expect(wrapper.get('[role="alert"]').text()).toContain('invalidInterval')
    await minutes.setValue(10)
    expect(wrapper.props('modelValue').intervalSeconds).toBe(600)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })
})
