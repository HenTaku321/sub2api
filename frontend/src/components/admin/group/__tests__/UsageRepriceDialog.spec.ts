import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { changedTokenModels, dateRange, usageReprice } from '@/api/admin/usageReprice'
import UsageRepriceDialog from '../UsageRepriceDialog.vue'
import reprice from '@/i18n/locales/zh/admin/reprice'
import type { AdminGroup } from '@/types'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { template: '<span />' } }))
const group = (models: string[], price = 3e-6) =>
  ({
    id: 7,
    name: 'Any',
    model_pricing: [{ models, input_price: price, billing_mode: 'token' }],
  }) as AdminGroup
const initial = dateRange(7, ['alias-b'])
const item = {
  id: 1,
  model: 'alias-b',
  created_at: new Date().toISOString(),
  user_id: 2,
  account_id: 3,
  balance: 0.05,
  original: 0,
  category: 'eligible',
  billing_type: 0,
  cost: { TotalCost: 0.05, ActualCost: 0.1 },
  account_cost: 0.05,
  effects: ['balance'],
}
const task = {
  id: 11,
  expires_at: new Date(Date.now() + 900000).toISOString(),
  total: 3,
  items: [
    item,
    { ...item, id: 2, category: 'review', reason: 'unknown' },
    { ...item, id: 3, category: 'skipped', reason: 'free' },
  ],
}
function dialog() {
  vi.spyOn(usageReprice, 'preview').mockResolvedValue(task as never)
  return mount(UsageRepriceDialog, {
    props: { group: group(['alias-a', 'alias-b']), initial },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: { reprice } } } })],
      stubs: {
        BaseDialog: { template: '<div><slot/><footer><slot name="footer"/></footer></div>' },
        teleport: true,
      },
    },
  })
}
afterEach(() => vi.restoreAllMocks())
describe('group repricing', () => {
  it('limits the prompt to changed aliases and uses seven local calendar days', () => {
    expect(changedTokenModels(group(['alias-a']), group(['alias-a', 'alias-b']))).toEqual(['alias-b'])
    expect(changedTokenModels(group(['alias-a']), group(['alias-a'], 5e-6))).toEqual(['alias-a'])
    expect(changedTokenModels(group(['alias-a']), group(['alias-a']))).toEqual([])
    const f = dateRange(7, [], new Date(2026, 11, 18, 12))
    expect(new Date(f.start)).toEqual(new Date(2026, 11, 12))
    expect(new Date(f.end)).toEqual(new Date(2026, 11, 19))
  })
  it('requires review and acknowledgment, then submits only selected IDs', async () => {
    const w = dialog()
    await flushPromises()
    const confirm = vi.spyOn(usageReprice, 'confirm').mockRejectedValue(new Error('stale'))
    expect(usageReprice.preview).toHaveBeenCalledWith(
      expect.objectContaining({ group_id: 7, models: ['alias-b'] }),
    )
    expect(w.text()).toContain('1 位用户扣后余额为负')
    expect(w.text()).toContain('已选 1 条')
    await w.get('footer input').setValue(true)
    await w
      .findAll('button')
      .find((b) => b.text().includes('待核实'))!
      .trigger('click')
    expect((w.get('tbody input').element as HTMLInputElement).checked).toBe(false)
    await w.get('tbody input').setValue(true)
    expect(w.get('footer button').attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('已选 2 条')
    await w.get('footer input').setValue(true)
    await w.get('footer button').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(11, [1, 2])
    await w.get('form input[type=number]').setValue('123')
    expect(w.find('footer button').exists()).toBe(false)
    w.unmount()
  })
  it('restricts a retry to uncharged items from the original selection', async () => {
    const cancelled = {
      ...task,
      status: 'cancelled',
      filters: initial,
      created_at: new Date().toISOString(),
      amount: 0,
      applied: 0,
      skipped: 0,
      total: 1,
      items: [{ ...item, id: 2, status: 'cancelled', category: 'review' }],
    }
    vi.spyOn(usageReprice, 'list').mockResolvedValue([cancelled] as never)
    vi.spyOn(usageReprice, 'task').mockResolvedValue(cancelled as never)
    const w = dialog()
    await flushPromises()
    const click = async (label: string) => {
      await w.findAll('button').find((b) => b.text() === label)!.trigger('click')
      await flushPromises()
    }
    await click('任务记录')
    await click('重新预览未补扣记录')
    expect(w.text()).toContain('已选 0 条')
    expect(w.text()).toContain('可补扣 · 0')
    expect(w.text()).toContain('待核实 · 1')
    expect(w.find('tbody input[aria-label="#2"]').exists()).toBe(true)
    w.unmount()
  })
})
