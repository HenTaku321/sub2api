import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import DubiasView from '../DubiasView.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import SearchInput from '@/components/common/SearchInput.vue'

const { list, plans, status, create, refresh, history, changes } = vi.hoisted(() => ({
  list: vi.fn(), plans: vi.fn(), status: vi.fn(), create: vi.fn(), refresh: vi.fn(), history: vi.fn(), changes: vi.fn()
}))
const { notifications, saveNotifications, testNotifications } = vi.hoisted(() => ({
  notifications: vi.fn(), saveNotifications: vi.fn(), testNotifications: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { list, getAvailableModels: async () => [] } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/api/admin/dubias', () => ({ dubiasAPI: {
  list: plans, status, create, refresh, history, changes, notifications, saveNotifications, testNotifications
} }))
vi.mock('@/composables/usePersistedPageSize', () => ({ getPersistedPageSize: () => 20 }))

function mountView() {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
  return mount(DubiasView, { global: { plugins: [i18n], stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /></div>' },
    DataTable: {
      props: ['data'],
      template: `<div><div v-for="row in data" :key="row.id">
        <slot name="cell-prediction" :row="row" /><slot name="cell-status" :row="row" />
        <slot name="cell-actions" :row="row" /></div><slot v-if="!data.length" name="empty" /></div>`
    },
    BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
    ConfirmDialog: true, PlatformTypeBadge: true, Icon: true, Pagination: true, AccountTestModal: true, SearchInput: true
  } } })
}

describe('DubiasView', () => {
  const data = { codex_version: '0.178.0', codex_source: 'synced', codex_template: null, codex_template_reason: 'waiting', timezone: 'UTC', references: { built_at: '2026-12-14', embedded_at: '2026-12-11', source: 'online', model_count: 83 } }
  const cursor = { plans: 0, references: 0 }
  let hidden = false
  beforeEach(() => {
    vi.clearAllMocks()
    hidden = false
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden)
    changes.mockReset().mockResolvedValue(cursor)
    plans.mockResolvedValue({ items: [], total: 0, pages: 1 })
    status.mockResolvedValue(data)
    notifications.mockResolvedValue({
      enabled: false, chat_id: '-1001', bot_token_configured: true, encryption_key_configured: true, include_manual: true,
      events: { success: false, failure: true, incomplete: false, model_changed: true, family_changed: true, bank_changed: false }
    })
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('tests an unsaved Telegram destination and keeps the stored token out of settings updates', async () => {
    const wrapper = mountView()
    try {
      await flushPromises()
      expect(notifications).not.toHaveBeenCalled()
      await wrapper.findAll('button').find(b => b.text() === '通知设置')!.trigger('click')
      await flushPromises()
      const token = wrapper.get<HTMLInputElement>('[name="bot_token"]')
      expect(token.element.type).toBe('password')
      expect(token.element.value).toBe('')
      expect(token.attributes('placeholder')).toContain('留空保留')
      await wrapper.get('[name="chat_id"]').setValue(' @new_channel ')
      await wrapper.findAll('button').find(b => b.text() === '发送测试消息')!.trigger('click')
      await flushPromises()
      expect(testNotifications).toHaveBeenCalledWith({ chat_id: '@new_channel' })
      expect(saveNotifications).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('已发送测试消息')
      await wrapper.get('[name="enabled"]').setValue(true)
      await wrapper.get('[name="success"]').setValue(true)
      await wrapper.get('[name="include_manual"]').setValue(false)
      await wrapper.get('#dubias-notifications').trigger('submit')
      await flushPromises()
      expect(saveNotifications).toHaveBeenCalledWith({
        enabled: true, chat_id: '@new_channel', clear_bot_token: false, include_manual: false,
        events: { success: true, failure: true, incomplete: false, model_changed: true, family_changed: true, bank_changed: false }
      })
      expect(wrapper.find('#dubias-notifications').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('allows testing a new token without a fixed key but does not let the form save it', async () => {
    notifications.mockResolvedValueOnce({
      enabled: false, chat_id: '', bot_token_configured: false, encryption_key_configured: false, include_manual: true,
      events: { success: false, failure: false, incomplete: false, model_changed: true, family_changed: false, bank_changed: false }
    })
    const wrapper = mountView()
    try {
      await flushPromises()
      await wrapper.findAll('button').find(b => b.text() === '通知设置')!.trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('TOTP_ENCRYPTION_KEY')
      const test = wrapper.findAll('button').find(b => b.text() === '发送测试消息')!
      expect(test.attributes('disabled')).toBeDefined()
      await wrapper.get('[name="chat_id"]').setValue('123')
      await wrapper.get('[name="bot_token"]').setValue('123:demo')
      expect(wrapper.get('button[form="dubias-notifications"]').attributes('disabled')).toBeDefined()
      await test.trigger('click')
      await flushPromises()
      expect(testNotifications).toHaveBeenCalledWith({ chat_id: '123', bot_token: '123:demo' })
      expect(saveNotifications).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

  it('shows a Telegram test error and clears credentials only on an explicit save', async () => {
    testNotifications.mockRejectedValueOnce({ reason: 'TELEGRAM_CHAT_INVALID', message: 'untranslated' })
    const wrapper = mountView()
    try {
      await flushPromises()
      await wrapper.findAll('button').find(b => b.text() === '通知设置')!.trigger('click')
      await flushPromises()
      await wrapper.get('[name="enabled"]').setValue(true)
      await wrapper.get('[name="bot_token"]').setValue('123:demo')
      const test = wrapper.findAll('button').find(b => b.text() === '发送测试消息')!
      await test.trigger('click')
      await flushPromises()
      expect(testNotifications).toHaveBeenCalledWith({ chat_id: '-1001', bot_token: '123:demo' })
      expect(wrapper.get('[role="alert"]').text()).toContain('Chat ID')
      await wrapper.get('[name="clear_bot_token"]').setValue(true)
      expect(wrapper.get<HTMLInputElement>('[name="bot_token"]').element.value).toBe('')
      expect(wrapper.get<HTMLInputElement>('[name="enabled"]').element.checked).toBe(false)
      expect(test.attributes('disabled')).toBeDefined()
      expect(saveNotifications).not.toHaveBeenCalled()
      await wrapper.get('#dubias-notifications').trigger('submit')
      await flushPromises()
      expect(saveNotifications).toHaveBeenCalledWith(expect.objectContaining({ clear_bot_token: true, enabled: false }))
      expect(saveNotifications.mock.calls[0][0]).not.toHaveProperty('bot_token')
    } finally { wrapper.unmount() }
  })

  it('distinguishes the current Codex template from the source saved with each run', async () => {
    const row = { id: 9, account_name: 'Demo', model_id: 'gpt-test' }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    status.mockResolvedValue({ ...data, codex_template: {
      captured_at: '2026-12-15T11:00:00Z', messages: 7, input_tokens: 100000, fill_tokens: 16384
    } })
    history.mockResolvedValue({ items: [
      { started_at: '2026-12-15T10:00:00Z', status: 'failed', samples: [], codex_context: { source: 'fallback', reason: 'incremental' } },
      { started_at: '2026-12-15T09:00:00Z', status: 'failed', samples: [], codex_context: { source: 'fallback' } },
      { started_at: '2026-12-14T10:00:00Z', status: 'failed', samples: [], codex_context: { source: 'sampled', fill_tokens: 1290 } }
    ], total: 3, pages: 1 })
    const wrapper = mountView()
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('7 条消息 · 原始输入 100000 tokens · 预计填充 16384 tokens')
      await (wrapper.vm as any).history(row, 1)
      expect(wrapper.text()).toContain('简化格式回退 · 最近的 Codex 请求为增量续写')
      expect(wrapper.text()).toContain('简化格式回退 · 未使用实采模板')
      expect(wrapper.text()).toContain('实采结构 + 测试正文 · 填充 1290 tokens')
    } finally { wrapper.unmount() }
  })

  it('keeps the fallback version until a capture updates just the template card', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    changes.mockResolvedValue({ ...cursor, template: 1 })
    status.mockResolvedValue({ ...data, codex_template_reason: 'unmatched' })
    const wrapper = mountView()
    try {
      await flushPromises()
      const card = wrapper.get('[aria-labelledby="dubias-codex"]')
      expect(card.text()).toContain('兜底请求版本')
      expect(card.text()).toContain('0.178.0')
      expect(card.text()).toContain('自动同步')
      expect(card.text()).toContain('未识别到 Codex User-Agent')
      changes.mockResolvedValue({ ...cursor, template: 2 })
      status.mockResolvedValue({ ...data, codex_template_reason: '', codex_template: {
        captured_at: '2026-12-15T11:00:00Z', messages: 2, fill_tokens: 68
      } })
      await vi.advanceTimersByTimeAsync(500)
      expect(card.text()).toContain('已采集')
      expect(card.text()).toContain('2 条消息')
      expect(card.text()).not.toContain('兜底请求版本')
      expect(card.text()).not.toContain('简化格式回退')
      expect(plans).toHaveBeenCalledOnce()
      expect(status).toHaveBeenCalledTimes(2)
    } finally { wrapper.unmount() }
  })

  it('refreshes the plan list and open history separately from reference changes, not on idle replies', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    const row = { id: 9, account_name: 'Demo', model_id: 'gpt-test', queued: true }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    history.mockResolvedValue({ items: [], total: 12, pages: 2 })
    const wrapper = mountView()
    try {
      await flushPromises()
      expect(changes).toHaveBeenCalledWith(undefined, expect.any(AbortSignal))
      await (wrapper.vm as any).history(row, 2)
      await vi.advanceTimersByTimeAsync(500)
      expect(changes).toHaveBeenLastCalledWith(cursor, expect.any(AbortSignal))
      expect(plans).toHaveBeenCalledOnce()
      expect(history).toHaveBeenCalledOnce()
      expect(status).toHaveBeenCalledOnce()

      changes.mockResolvedValue({ plans: 1, references: 0 })
      plans.mockResolvedValue({ items: [{ ...row, queued: false, running: true }], total: 1, pages: 1 })
      await vi.advanceTimersByTimeAsync(500)
      expect(plans).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain('检测中')
      expect(history).toHaveBeenCalledTimes(2)
      expect(history).toHaveBeenLastCalledWith(9, 2)
      expect(status).toHaveBeenCalledOnce()

      changes.mockResolvedValue({ plans: 1, references: 2 })
      status.mockResolvedValue({ ...data, references: { ...data.references, model_count: 84 } })
      await vi.advanceTimersByTimeAsync(500)
      expect(status).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain('84 个模型')
      expect(plans).toHaveBeenCalledTimes(2)
      expect(history).toHaveBeenCalledTimes(2)
    } finally { wrapper.unmount() }
  })

  it('reconciles an idle cursor and keeps the previous rows on a failed background read', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    const row = { id: 9, account_name: 'Demo', model_id: 'gpt-test', queued: true }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    const wrapper = mountView()
    try {
      await flushPromises()
      plans.mockRejectedValueOnce(new Error('offline'))
      vi.setSystemTime(Date.now() + 60000)
      await vi.advanceTimersByTimeAsync(500)
      expect(plans).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain('排队中')
      expect(wrapper.find('[role="alert"]').exists()).toBe(true)
      await vi.advanceTimersByTimeAsync(500)
      expect(plans).toHaveBeenCalledTimes(3)
      expect(wrapper.find('[role="alert"]').exists()).toBe(false)
      expect(status).toHaveBeenCalledTimes(2)
    } finally { wrapper.unmount() }
  })

  it('keeps a reference invalidation received during a pending read', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    let finish!: (value: typeof data) => void
    status.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountView()
    try {
      await flushPromises()
      changes.mockResolvedValue({ plans: 0, references: 1 })
      await vi.advanceTimersByTimeAsync(500)
      expect(status).toHaveBeenCalledOnce()
      finish(data)
      await flushPromises()
      expect(status).toHaveBeenCalledTimes(2)
      expect(plans).toHaveBeenCalledOnce()
    } finally { wrapper.unmount() }
  })

  it('falls back to snapshots, backs off, and cancels long polls when hidden or unmounted', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    changes.mockRejectedValueOnce(new Error('offline'))
    const wrapper = mountView()
    let resumed!: AbortSignal
    try {
      await flushPromises()
      expect(plans).toHaveBeenCalledOnce()
      await vi.advanceTimersByTimeAsync(2999)
      expect(changes).toHaveBeenCalledOnce()
      await vi.advanceTimersByTimeAsync(1)
      expect(plans).toHaveBeenCalledTimes(2)
      changes.mockImplementationOnce((_: unknown, signal: AbortSignal) => new Promise(resolve => {
        signal.addEventListener('abort', () => resolve({ plans: 1, references: 1 }), { once: true })
      }))
      await vi.advanceTimersByTimeAsync(500)
      const signal = changes.mock.calls[2][1] as AbortSignal
      expect(signal.aborted).toBe(false)
      hidden = true
      document.dispatchEvent(new Event('visibilitychange'))
      expect(signal.aborted).toBe(true)
      await vi.advanceTimersByTimeAsync(60000)
      expect(changes).toHaveBeenCalledTimes(3)
      hidden = false
      document.dispatchEvent(new Event('visibilitychange'))
      await flushPromises()
      expect(changes).toHaveBeenLastCalledWith(undefined, expect.any(AbortSignal))
      expect(plans).toHaveBeenCalledTimes(3)
      resumed = changes.mock.calls[3][1]
    } finally { wrapper.unmount() }
    expect(resumed.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(60000)
    expect(changes).toHaveBeenCalledTimes(4)
  })

  it('searches accounts and opens the dedicated test on demand', async () => {
    refresh.mockResolvedValue({ ...data, references: { ...data.references, checking: true } })
    const row = { id: 42, name: 'test', platform: 'openai', type: 'apikey', status: 'active' }
    const deepseek = { ...row, id: 43, platform: 'deepseek' }
    const items = [
      row, deepseek, { ...row, id: 44, type: 'bedrock' },
      { ...deepseek, id: 45, type: 'oauth' },
      { ...deepseek, id: 46, extra: { synthetic_ui_test: true } }
    ]
    list.mockResolvedValue({ items, total: items.length, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(plans).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('2026-12-14')
    const bank = wrapper.get('[aria-labelledby="dubias-bank"]')
    const codex = wrapper.get('[aria-labelledby="dubias-codex"]')
    expect(bank.get('strong').element.parentElement?.textContent).toContain('83 个模型')
    expect(codex.text()).toContain('0.178.0')
    expect(codex.text()).toContain('自动同步')
    expect(codex.find('button').exists()).toBe(false)
    await bank.get('button').trigger('click')
    await flushPromises()
    expect(bank.text()).toContain('正在检查更新')
    expect(codex.text()).not.toContain('正在检查更新')
    expect(refresh).toHaveBeenCalledOnce()
    vm.switchView('accounts')
    await flushPromises()
    expect(list).toHaveBeenCalledWith(1, 20, expect.objectContaining({ lite: '1' }), expect.anything())
    expect(list.mock.calls[0][2]).not.toHaveProperty('platform')
    const search = wrapper.getComponent(SearchInput)
    search.vm.$emit('update:modelValue', ' test ')
    search.vm.$emit('search', ' test ')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ search: 'test' }), expect.anything())
    const modal = wrapper.getComponent(AccountTestModal)
    expect(modal.props('show')).toBe(false)
    const [configure, configureDeepseek, ...unsupported] = wrapper.findAll('button.btn-primary').filter(b => b.text().includes('配置检测'))
    expect(unsupported).toHaveLength(3)
    for (const button of unsupported) expect(button.attributes('disabled')).toBeDefined()
    await configure.trigger('click')
    expect(modal.props()).toMatchObject({ show: true, fingerprintOnly: true, account: row })
    modal.vm.$emit('close')
    await flushPromises()
    expect(modal.props('show')).toBe(false)
    await configureDeepseek.trigger('click')
    expect(modal.props()).toMatchObject({ show: true, fingerprintOnly: true, account: deepseek })
    modal.vm.$emit('close')
    await flushPromises()
    vm.selectPage()
    vm.openEditor()
    await flushPromises()
    await wrapper.get('input[name="model_id"]').setValue('gpt-test')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(create).toHaveBeenCalledWith([42, 43], 'gpt-test', {
      cron_expression: '0 0 * * *', max_results: 100, enabled: true, use_codex: true,
      fingerprint_warmup: false, fingerprint_concurrent: false
    })
    expect(vm.view).toBe('plans')
    wrapper.unmount()
  })

  it('shows a tentative ranking separately from the last full score in the plan and history', async () => {
    const latest = {
      status: 'partial', started_at: '2026-12-17T01:00:00Z', elapsed_ms: 500,
      ranking: { decision: 'partial', used_outputs: 2, family: 'New family', built_at: '2026-12-14', results: [{ display_name: 'Tentative model', probability: null }] },
      samples: [{ sample: 1, error: 'Upstream unavailable', diagnostic: { stage: 'stream', http_status: 200, code: 'upstream_error' } }]
    }
    const row = { id: 4, account_name: 'Demo', model_id: 'gpt-test', last_scored: { display_name: 'Previous model' }, latest }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    history.mockResolvedValue({ items: [latest], total: 1, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('Previous model')
    expect(wrapper.text()).toContain('显示上次完整评分结果')
    expect(wrapper.text()).toContain('初步匹配：Tentative model')
    await wrapper.findAll('button').find(b => b.text().includes('历史记录'))!.trigger('click')
    await flushPromises()
    const partial = wrapper.get('details > summary').text()
    expect(partial).toContain('初步匹配：Tentative model（仅 2/3 个样本有效，不计算概率）')
    expect(partial).not.toContain('→')
    expect(wrapper.get('details').text()).toContain('1. Tentative model')
    expect(wrapper.get('details').text()).toContain('参考排名 · 有效样本 2/3')
    expect(wrapper.get('details details').text()).toContain('upstream_error')
    expect(wrapper.text()).not.toContain('重试此条')
    expect(wrapper.get('details').text()).not.toContain('%')
    wrapper.unmount()
  })

  it('marks simultaneous score changes and preserves the previous candidate after HTTP 429', async () => {
    const latest = {
      status: 'failed', started_at: '2026-12-16T01:00:00Z', elapsed_ms: 400, error: 'Too many requests',
      diagnostic: { stage: 'http', http_status: 429, completed: 2, sample: 3, elapsed_ms: 50, request_id: 'req-429' },
      samples: [{ sample: 1, candidate: 'First sample' }]
    }
    const scored = {
      status: 'scored', started_at: '2026-12-15T01:00:00Z', elapsed_ms: 126938, model_changed: true, family_changed: true, bank_changed: true,
      previous: { display_name: 'Old model', family: 'Old family', built_at: '2026-12-11' },
      ranking: { decision: 'scored', family: 'New family', built_at: '2026-12-14', results: [{ display_name: 'New model', probability: 0.76 }] }
    }
    const row = { id: 3, account_name: 'Demo', model_id: 'gpt-test', last_scored: { display_name: 'New model' }, latest }
    plans.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    const unchanged = { status: 'scored', started_at: '2026-12-14T01:00:00Z', elapsed_ms: 52087, ranking: scored.ranking, samples: [] }
    history.mockResolvedValue({ items: [latest, scored, unchanged], total: 3, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('HTTP 429')
    expect(wrapper.text()).toContain('New model')
    expect(wrapper.text()).toContain('显示上次完整评分结果')
    await wrapper.findAll('button').find(b => b.text().includes('历史记录'))!.trigger('click')
    await flushPromises()
    expect(history).toHaveBeenCalledWith(3, 1)
    const reports = wrapper.findAll('details')
    expect(reports[0].text()).toContain('req-429')
    expect(reports[0].text()).toContain('First sample')
    expect(reports[0].get('summary').text()).toContain('检测失败 · HTTP 429')
    const changed = reports[1].get('summary').text()
    expect(changed).toContain('最相似模型：Old model → New model')
    expect(changed).toContain('模型家族：Old family → New family')
    expect(changed).toContain('参考库版本已变化')
    expect(changed).toContain('匹配概率 76.00%')
    expect(changed).toContain('耗时 2 分 7 秒')
    const normal = reports[2].get('summary').text()
    expect(normal).toContain('最相似模型：New model')
    expect(normal).toContain('匹配概率 76.00%')
    expect(normal).not.toContain('→')
    expect(wrapper.text()).toContain('上次与本次完整评分')
    wrapper.unmount()
  })
})
