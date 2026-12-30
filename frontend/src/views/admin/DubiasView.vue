<template>
  <AppLayout>
    <TablePageLayout>
      <template #actions>
        <div v-if="info && (effects || bank)" class="grid gap-3 text-sm text-gray-700 dark:text-gray-200 lg:grid-cols-[2fr_1fr]">
          <section v-if="effects" class="card flex flex-col items-start justify-center gap-3 p-4">
            <p>{{ t(fx + 'plansHint') }}</p>
            <button class="btn btn-primary btn-sm" @click="emit('quick')">{{ t(fx + 'quick') }}</button>
          </section>
          <section v-else-if="bank" aria-labelledby="dubias-bank" class="card min-w-0 space-y-2 p-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 id="dubias-bank" class="font-semibold">{{ t(ns + 'bank') }}</h2>
              <button class="btn btn-secondary btn-sm" :disabled="checking || (bank.checking && !statusError)" @click="loadStatus(true)">{{ t(ns + 'check') }}</button>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <strong class="font-mono text-base">{{ date(bank.built_at) }}</strong>
              <span class="rounded-full bg-cyan-500/10 px-2 py-0.5 text-xs text-cyan-700 dark:text-cyan-300">{{ t(ns + bank.source) }}</span>
              <span class="text-xs">{{ t(ns + 'models', { count: bank.model_count }) }}</span>
            </div>
            <div class="flex flex-wrap gap-x-3 gap-y-1 text-xs [overflow-wrap:anywhere]" aria-live="polite">
              <p v-if="statusError" role="alert" class="text-rose-600 dark:text-rose-400">{{ statusError }}</p>
              <p v-else :class="bank.error ? 'text-rose-600 dark:text-rose-400' : 'text-emerald-700 dark:text-emerald-400'">
                {{ bank.checking ? t(ns + 'checking') : bank.error ? t(ns + 'updateFailed') + ' · ' + bank.error : bank.checked_at ? t(ns + 'current') : '—' }}
              </p>
              <span class="text-gray-500 dark:text-gray-400">{{ t(ns + 'embedded') }} {{ date(bank.embedded_at) }}</span>
            </div>
            <div class="flex flex-wrap gap-x-5 gap-y-1 text-xs tabular-nums text-gray-500 dark:text-gray-400">
              <p>{{ t(ns + 'checked') }} {{ checkTime(bank.checked_at) }}</p>
              <p v-if="bank.next_check_at">{{ t(ns + 'nextCheck') }} {{ checkTime(bank.next_check_at) }}</p>
            </div>
            <p v-if="bank.cache_warning" class="text-xs text-amber-700 dark:text-amber-400">{{ t(ns + 'cacheWarning') }}</p>
          </section>
          <section aria-labelledby="dubias-codex" class="card min-w-0 space-y-2 p-4" aria-live="polite">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 id="dubias-codex" class="font-semibold lg:leading-[30px]">{{ t(ns + 'templateTitle') }}</h2>
              <span class="rounded-full px-2 py-0.5 text-xs" :class="info.codex_template ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'bg-gray-500/10 text-gray-600 dark:text-gray-300'">
                {{ t(ns + (info.codex_template ? 'templateReady' : 'templateWaiting')) }}
              </span>
            </div>
            <div v-if="info.codex_template" class="space-y-1 text-xs">
              <p>{{ t(ns + 'templateCaptured') }} {{ time(info.codex_template.captured_at) }}</p>
              <p>{{ t(ns + 'templateStats', { count: info.codex_template.messages, input: info.codex_template.input_tokens ?? '—', fill: info.codex_template.fill_tokens }) }}</p>
            </div>
            <div v-else class="space-y-1 text-xs leading-5">
              <div v-if="info.codex_version" class="flex flex-wrap items-center gap-2">
                <span>{{ t(ns + 'fallbackVersion') }}</span>
                <strong class="font-mono text-sm">{{ info.codex_version }}</strong>
                <span class="rounded-full bg-violet-500/10 px-2 py-0.5 text-violet-700 dark:text-violet-300">{{ t(ns + info.codex_source) }}</span>
              </div>
              <p>{{ fingerprintContextLabel({ source: 'fallback', reason: info.codex_template_reason }, t) }}</p>
            </div>
            <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'templateHint') }}</p>
          </section>
        </div>
        <div v-else class="card p-4 text-sm">{{ statusError || t('common.loading') }}</div>
      </template>
      <template #filters>
        <div v-if="pinned" class="mb-3 flex flex-wrap items-center gap-2 rounded-lg bg-primary-500/10 p-3 text-sm">
          <strong>{{ t(fx + 'compare') }} · {{ pinned.title }} · {{ time(pinned.run.started_at) }}</strong>
          <span>{{ t(fx + 'compareHint') }}</span>
          <button class="btn btn-secondary btn-sm" @click="pinned = undefined">{{ t(fx + 'unpin') }}</button>
        </div>
        <div class="mb-3 flex flex-wrap items-center gap-2">
          <button v-for="tab in ['plans', 'accounts']" :key="tab" class="btn btn-sm" :class="view === tab ? 'btn-primary' : 'btn-secondary'" @click="switchView(tab)">{{ t(ns + tab) }}</button>
          <div class="ml-auto flex flex-wrap gap-2">
            <button v-if="view === 'plans'" class="btn btn-primary btn-sm" @click="switchView('accounts')">+ {{ t(ns + 'create') }}</button>
            <button v-else class="btn btn-primary btn-sm" :disabled="!picked.length" @click="openEditor()">{{ t(ns + 'create') }} ({{ picked.length }})</button>
          </div>
        </div>
        <div v-if="view === 'plans'" class="flex items-center justify-between gap-2">
          <SearchInput v-model="plans.params.search" class="min-w-0 sm:max-w-sm" :placeholder="t(ns + 'search')" @search="plans.reload" />
          <button class="btn btn-secondary shrink-0 whitespace-nowrap" @click="refresh"><Icon name="refresh" size="sm" />{{ t('common.refresh') }}</button>
        </div>
        <div v-else class="flex flex-wrap items-center justify-between gap-3">
          <div class="w-full sm:w-80">
            <SearchInput v-model="params.search" :placeholder="t('admin.accounts.searchAccounts')" @search="reload" />
          </div>
          <button class="btn btn-secondary btn-sm" @click="selectPage">{{ t(ns + 'selectPage') }}</button>
          <button v-if="picked.length" class="btn btn-secondary btn-sm" @click="picked = []">{{ t(ns + 'clear') }}</button>
          <button type="button" class="btn btn-secondary" :disabled="loading" @click="load()">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
            {{ t('common.refresh') }}
          </button>
        </div>
        <p v-if="view === 'plans' && planError && planRows.length" role="alert" class="mt-2 text-sm text-rose-600 dark:text-rose-400">{{ planError }}</p>
      </template>
      <template #table>
        <DataTable v-if="view === 'plans'" :columns="planColumns" :data="planRows" :loading="planLoading && !planRows.length">
          <template #cell-target="{ row }">
            <div class="font-semibold">{{ row.account_name }} <small class="font-normal text-gray-500">#{{ row.account_id }}</small></div>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ row.model_id }}</p>
          </template>
          <template #cell-schedule="{ row }">
            <code class="text-xs">{{ row.cron_expression }}</code>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ row.enabled ? time(row.next_run_at) : t(ns + 'paused') }}</p>
          </template>
          <template v-if="effects" #cell-task="{ row }">
            <p class="max-w-xs line-clamp-2 [overflow-wrap:anywhere]" :title="row.effect_prompt">{{ row.effect_prompt || t(fx + 'scene') }}</p>
          </template>
          <template v-if="!effects" #cell-prediction="{ row }">
            <strong class="text-cyan-700 dark:text-cyan-300">{{ row.last_scored?.display_name || '—' }}</strong>
            <span v-if="row.latest?.status === 'scored' && row.latest.ranking?.results?.[0]?.probability != null" class="ml-2 text-xs tabular-nums">{{ (row.latest.ranking.results[0].probability * 100).toFixed(2) }}%</span>
            <small v-if="row.last_scored && row.latest?.status !== 'scored'" class="block">{{ t(ns + 'lastValid') }}</small>
          </template>
          <template #cell-status="{ row }">
            <span class="font-medium" :class="row.running || row.queued ? 'text-blue-700 dark:text-blue-300' : tone(row.latest)">{{ row.running ? t(ns + 'running') : row.queued ? t(ns + 'queued') : summary(row.latest) }}</span>
            <small v-if="row.latest?.bank_changed" class="block text-amber-600">{{ t(ns + 'bankChanged') }}</small>
            <small class="block text-gray-500 dark:text-gray-400">{{ time(row.latest?.started_at) }}</small>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex flex-wrap items-center gap-2 text-xs lg:flex-nowrap">
              <button class="btn btn-primary btn-sm" :disabled="busy(row)" @click="mutate(() => dubiasAPI.run(row.id))">{{ t(ns + 'run') }}</button>
              <button class="btn btn-secondary btn-sm" @click="history(row)">{{ t(ns + 'history') }}</button>
              <button class="action" :disabled="busy(row)" @click="openEditor(row)">{{ t('common.edit') }}</button>
              <button class="action" :disabled="busy(row)" @click="togglePlan(row)">{{ t(ns + (row.enabled ? 'pause' : 'resume')) }}</button>
              <button class="action text-rose-600 dark:text-rose-400" :disabled="busy(row)" @click="removing = row">{{ t('common.delete') }}</button>
            </div>
          </template>
          <template #empty>
            <p v-if="planError" role="alert" class="py-10 text-center text-rose-600 dark:text-rose-400">{{ planError }}</p>
            <p v-else class="py-10 text-center text-gray-500">{{ plans.params.search ? t('empty.noData') : t(ns + 'empty') }}</p>
          </template>
        </DataTable>
        <DataTable v-else :columns="columns" :data="accounts" :loading="loading">
          <template #cell-name="{ row }">
            <input type="checkbox" class="mr-3" :aria-label="row.name" :checked="picked.some(a => a.id === row.id)" :disabled="!supportsDubias(row)" @change="pick(row)" />
            <span class="font-medium text-gray-900 dark:text-white">{{ row.name }}</span>
            <span class="ml-2 text-xs text-gray-500">#{{ row.id }}</span>
          </template>
          <template #cell-platform="{ row }">
            <PlatformTypeBadge :platform="row.platform" :type="row.type" />
          </template>
          <template #cell-status="{ row }">
            {{ t('admin.accounts.status.' + row.status) }}
          </template>
          <template #cell-actions="{ row }">
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="!supportsDubias(row)"
              @click="effects ? emit('quick', row.id) : selected = row"
            >
              <Icon name="beaker" size="sm" />
              {{ t(effects ? fx + 'quick' : 'admin.accounts.openai.fingerprint.configure') }}
            </button>
          </template>
          <template #empty>
            <p class="py-8 text-center text-gray-500 dark:text-gray-400">
              {{ failed ? t('admin.accounts.failedToLoad') : t('empty.noData') }}
            </p>
          </template>
        </DataTable>
      </template>
      <template #pagination>
        <Pagination v-if="view === 'plans' && plans.pagination.total" :total="plans.pagination.total" :page="plans.pagination.page" :page-size="plans.pagination.page_size" @update:page="plans.handlePageChange" @update:page-size="plans.handlePageSizeChange" />
        <Pagination
          v-if="view === 'accounts' && pagination.total > 0"
          :total="pagination.total"
          :page="pagination.page"
          :page-size="pagination.page_size"
          @update:page="handlePageChange"
          @update:page-size="handlePageSizeChange"
        />
      </template>
    </TablePageLayout>
    <DubiasPlanDialog v-if="editing" :effects="effects" :accounts="picked" :plan="edited" :timezone="info?.timezone" @saved="saved" @close="editing = false" />
    <ConfirmDialog :show="!!removing" danger :title="t('common.delete')" :message="t(ns + 'remove', { name: removing?.account_name, model: removing?.model_id })" @cancel="removing = undefined" @confirm="removePlan" />
    <BaseDialog :show="!!opened" :width="effects ? 'full' : 'wide'" :title="t(ns + 'history') + ' · ' + (opened?.account_name || '') + ' / ' + (opened?.model_id || '')" @close="closeHistory">
      <p v-if="historyLoading && !runs.length">{{ t('common.loading') }}</p>
      <p v-else-if="historyError" role="alert" class="text-rose-600 dark:text-rose-400">{{ historyError }}</p>
      <p v-else-if="!runs.length">{{ t('empty.noData') }}</p>
      <p v-else class="mb-3 text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t(effects ? fx + 'historyHint' : ns + 'historyHint') }}</p>
      <template v-if="effects && opened && currentRun">
        <div class="mb-3 flex gap-2 overflow-x-auto pb-2">
          <button v-for="run in runs" :key="run.started_at" class="btn btn-sm shrink-0 flex-col"
                  :class="currentRun === run ? 'btn-primary' : 'btn-secondary'"
                  :aria-pressed="currentRun === run" @click="activeTime = run.started_at">
            <span>{{ time(run.started_at) }}</span>
            <span>{{ summary(run) }} · {{ duration(run.elapsed_ms) }}</span>
          </button>
        </div>
        <div class="mb-3 grid gap-3" :class="{ 'lg:grid-cols-2': comparing }">
          <ModelEffectResultCard v-if="comparing && pinned" :key="pinned.run.started_at" :title="pinned.title" :run="pinned.run">
            <button class="btn btn-secondary btn-sm" @click="pinned = undefined">{{ t(fx + 'unpin') }}</button>
          </ModelEffectResultCard>
          <ModelEffectResultCard :key="opened.id + ':' + currentRun.started_at" :title="effectTitle(opened)" :run="currentRun">
            <button v-if="!comparing && currentRun.effect" class="btn btn-secondary btn-sm"
                    @click="togglePin(opened, currentRun)">{{ t(fx + (pinned ? 'unpin' : 'add')) }}</button>
          </ModelEffectResultCard>
        </div>
        <p v-if="pinned && !comparing" class="mb-2 text-xs">{{ t(fx + 'compareHint') }}</p>
      </template>
      <details v-for="(run, i) in fingerprintRuns" :key="run.started_at" :open="i === 0" class="mb-3 rounded-xl border border-gray-200 p-3 text-sm dark:border-dark-600">
        <summary class="cursor-pointer leading-relaxed [overflow-wrap:anywhere]" :class="tone(run)">
          <span class="whitespace-nowrap tabular-nums">{{ time(run.started_at) }}</span> ·
          {{ summary(run, true) }} ·
          <span class="whitespace-nowrap tabular-nums" :title="run.elapsed_ms + ' ms'">{{ t(ns + 'elapsed') }} {{ duration(run.elapsed_ms) }}</span>
        </summary>
        <div class="mt-3 space-y-2">
          <p v-if="run.previous && (run.bank_changed || run.family_changed || run.model_changed)" class="text-xs text-amber-700 dark:text-amber-300">{{ t(ns + 'previous') }} {{ run.previous.display_name }} · {{ run.previous.family }} · {{ date(run.previous.built_at) }}</p>
          <DubiasReport :codex-context="run.codex_context" :samples="run.samples" :ranking="run.ranking" :error="run.error" :diagnostic="run.diagnostic" fingerprint />
        </div>
      </details>
      <div v-if="opened && historyPages > 1" class="flex items-center justify-center gap-4">
        <button class="btn btn-secondary" :disabled="historyPage <= 1" @click="history(opened, historyPage - 1)">←</button>
        {{ historyPage }} / {{ historyPages }}
        <button class="btn btn-secondary" :disabled="historyPage >= historyPages" @click="history(opened, historyPage + 1)">→</button>
      </div>
    </BaseDialog>
    <AccountTestModal v-if="!effects" :show="!!selected" :account="selected" fingerprint-only @close="selected = null" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, reactive, ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import { useTableLoader } from '@/composables/useTableLoader'
import type { AccountListItem, BasePaginationResponse } from '@/types'
import { dubiasAPI, type DubiasCursor, type DubiasPlan, type DubiasStatus, type DubiasRun } from '@/api/admin/dubias'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAppStore } from '@/stores/app'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DubiasPlanDialog from '@/components/admin/account/DubiasPlanDialog.vue'
import ModelEffectResultCard from '@/components/admin/account/ModelEffectResultCard.vue'
import DubiasReport from '@/components/admin/account/DubiasReport.vue'
import { dubiasOptions, fingerprintContextLabel, supportsDubias } from '@/utils/dubias'

const props = defineProps<{ effects?: boolean }>()
const emit = defineEmits<{ quick: [accountId?: number] }>()
const fx = 'admin.modelEffects.'
const { t } = useI18n()
const selected = ref<AccountListItem | null>(null)
const failed = ref(false)
const columns = computed(() => [
  { key: 'name', label: t('admin.accounts.columns.name') },
  { key: 'platform', label: t('admin.accounts.columns.platformType') },
  { key: 'status', label: t('admin.accounts.columns.status') },
  { key: 'actions', label: t('admin.accounts.columns.actions') }
])

const { items: accounts, params, pagination, loading, load, reload, handlePageChange, handlePageSizeChange } = useTableLoader({
  initialParams: { search: '' },
  fetchFn: async (page, size, filters, options) => {
    failed.value = false
    try {
      return await adminAPI.accounts.list(page, size, {
        lite: '1', include_scheduler_score: '0', search: filters.search.trim(),
        sort_by: 'name', sort_order: 'asc'
      }, options)
    } catch (error) {
      if (options?.signal?.aborted) throw error
      failed.value = true
      return { items: [], total: 0, page, page_size: size, pages: 0 }
    }
  }
})

const ns = 'admin.accounts.dubias.'
const app = useAppStore()
const info = ref<DubiasStatus>()
const bank = computed(() => info.value?.references)
const view = ref('plans')
const picked = ref<AccountListItem[]>([])
const editing = ref(false)
const edited = ref<DubiasPlan>()
const removing = ref<DubiasPlan>()
const saving = ref(false)
const checking = ref(false)
const statusError = ref('')
const planError = ref('')
const historyError = ref('')
const opened = ref<DubiasPlan>()
const runs = ref<DubiasRun[]>([])
const fingerprintRuns = computed(() => props.effects ? [] : runs.value)
const activeTime = ref('')
const currentRun = computed(() => runs.value.find(run => run.started_at === activeTime.value) ?? runs.value[0])
const pinned = ref<{ id: number; title: string; run: DubiasRun }>()
const comparing = computed(() => !!pinned.value && (pinned.value.id !== opened.value?.id ||
  pinned.value.run.started_at !== currentRun.value?.started_at))
const effectTitle = (p: DubiasPlan) => p.account_name + ' #' + p.account_id + ' / ' + p.model_id
function togglePin(plan: DubiasPlan, run: DubiasRun) {
  pinned.value = pinned.value ? undefined : { id: plan.id, title: effectTitle(plan), run }
}
const historyPage = ref(1)
const historyPages = ref(1)
const historyLoading = ref(false)
let historyRequest = 0
const pending = reactive({ plans: false, history: false, status: false })
const planColumns = computed(() => ['target', 'schedule', props.effects ? 'task' : 'prediction', 'status', 'actions'].map(key => ({
  key, label: key === 'status' || key === 'actions' ? t('common.' + key) : t((key === 'task' ? fx : ns) + key)
})))
const plans = useTableLoader<DubiasPlan, { search: string }>({
  initialParams: { search: '' },
  fetchFn: async (page, size, params, opts): Promise<BasePaginationResponse<DubiasPlan>> => {
    const background = pending.plans
    pending.plans = false
    try {
      const result = await dubiasAPI.list(page, size, params.search.trim(), opts, props.effects)
      // The change cursor is global. Don't fetch up to ten full documents
      // for every unrelated account queued, started or finished in a batch.
      if (props.effects && opened.value && !opts?.signal?.aborted) {
        const updated = result.items.find(row => row.id === opened.value?.id)
        if (updated && updated.latest?.started_at !== opened.value.latest?.started_at) {
          opened.value = updated
          pending.history = true
        }
      }
      planError.value = ''
      return result
    } catch (e) {
      if (opts?.signal?.aborted) throw e
      planError.value = extractApiErrorMessage(e, t('common.error'))
      if (background) return { items: planRows.value, ...plans.pagination }
      return { items: [], total: 0, page, page_size: size, pages: 0 }
    }
  }
})
const { items: planRows, loading: planLoading } = plans
const date = (value?: string) => value?.slice(0, 10) || '—'
const checkTime = (value?: string) => value ? new Date(value).toLocaleString(undefined, {
  month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'
}) : '—'
const time = (value?: string) => value ? new Date(value).toLocaleString() : '—'
const busy = (p: DubiasPlan) => saving.value || p.running || p.queued
const tone = (r?: DubiasRun) => {
  if (!r) return 'text-gray-500'
  if (r.status === 'failed') return 'text-rose-600 dark:text-rose-400'
  if (r.status === 'success') return 'text-emerald-700 dark:text-emerald-400'
  if (r.model_changed || r.family_changed || r.bank_changed || r.status !== 'scored') return 'text-amber-700 dark:text-amber-300'
  return 'text-emerald-700 dark:text-emerald-400'
}
function duration(ms: number) {
  if (ms < 1000) return ms + ' ms'
  const seconds = Math.round(ms / 1000)
  if (seconds < 60) return t(ns + 'seconds', { seconds: (ms / 1000).toFixed(1) })
  return t(ns + 'minutesSeconds', { minutes: Math.floor(seconds / 60), seconds: seconds % 60 })
}

function summary(r?: DubiasRun, inHistory = false) {
  if (!r) return t(ns + 'pending')
  if (r.status === 'failed') {
    const http = r.diagnostic?.http_status
    return t(ns + 'failed') + (http && http >= 300 ? ' · HTTP ' + http : '')
  }
  if (r.status === 'success') return t(fx + 'generated')
  if (r.status === 'not_model') return t(ns + 'noMatch')
  const best = r.ranking?.results?.[0]
  if (!best?.display_name) return t(ns + 'insufficient')
  if (r.status === 'partial') {
    return t(ns + 'partial', { count: r.ranking?.used_outputs, candidate: best.display_name })
  }
  if (r.status !== 'scored') return t(ns + 'insufficient')

  // The plan table already has a prediction column. History needs the result on each row.
  const parts = []
  if (r.model_changed) {
    parts.push(t(ns + 'modelChanged', { previous: r.previous?.display_name || '—', candidate: best.display_name }))
  } else if (inHistory) {
    parts.push(t(ns + 'closest', { candidate: best.display_name }))
  }
  if (inHistory && best.probability != null) {
    parts.push(t(ns + 'probability', { value: (best.probability * 100).toFixed(2) }))
  }
  if (r.family_changed) {
    parts.push(t(ns + 'familyChanged', { previous: r.previous?.family || '—', family: r.ranking?.family || '—' }))
  }
  if (inHistory && r.bank_changed) parts.push(t(ns + 'bankChanged'))
  return parts.join(' · ') || t(ns + 'scored')
}
function showError(e: unknown) { app.showError(extractApiErrorMessage(e, t('common.error'))) }
function pick(row: AccountListItem) {
  const index = picked.value.findIndex(a => a.id === row.id)
  if (index >= 0) picked.value.splice(index, 1)
  else if (picked.value.length < 100) picked.value.push(row)
  else app.showError(t(ns + 'limit'))
}
function selectPage() {
  const ids = new Set(picked.value.map(a => a.id))
  for (const a of accounts.value) {
    if (!ids.has(a.id) && supportsDubias(a)) {
      if (picked.value.length >= 100) { app.showError(t(ns + 'limit')); break }
      picked.value.push(a)
    }
  }
}
function switchView(next: string) {
  view.value = next
  if (next === 'plans') void plans.load()
  else void load()
}
function openEditor(plan?: DubiasPlan) { edited.value = plan; editing.value = true }
function saved() {
  editing.value = false
  if (!edited.value) { picked.value = []; plans.params.search = ''; plans.pagination.page = 1 }
  switchView('plans')
}
async function mutate(action: () => Promise<unknown>) {
  if (saving.value) return
  saving.value = true
  try { await action(); await plans.load() } catch (e) { showError(e) } finally { saving.value = false }
}
function togglePlan(p: DubiasPlan) {
  void mutate(() => dubiasAPI.update(p.id, { ...dubiasOptions(p), enabled: !p.enabled }))
}
function removePlan() {
  const id = removing.value?.id
  removing.value = undefined
  if (id) void mutate(async () => {
    await dubiasAPI.delete(id)
    if (pinned.value?.id === id) pinned.value = undefined
    if (planRows.value.length === 1 && plans.pagination.page > 1) plans.pagination.page--
  })
}
function closeHistory() {
  historyRequest++
  pending.history = false
  historyLoading.value = false
  opened.value = undefined
  runs.value = []
}
async function history(p: DubiasPlan, page = 1, silent = false) {
  pending.history = false
  const req = ++historyRequest
  opened.value = p
  historyLoading.value = true
  historyPage.value = page
  if (!silent) {
    activeTime.value = ''
    historyError.value = ''
    runs.value = []
    historyPages.value = 1
  }
  try {
    const res = await dubiasAPI.history(p.id, page)
    if (req !== historyRequest) return
    historyError.value = ''
    historyPages.value = res.pages
    runs.value = res.items
  } catch (e) {
    if (req === historyRequest) historyError.value = extractApiErrorMessage(e, t('common.error'))
  } finally {
    if (req === historyRequest) historyLoading.value = false
  }
}
async function loadStatus(force = false) {
  if (checking.value) return
  pending.status = false
  checking.value = true
  try {
    info.value = force ? await dubiasAPI.refresh() : await dubiasAPI.status()
    statusError.value = ''
  } catch (e) {
    statusError.value = extractApiErrorMessage(e, t('common.error'))
    if (force) showError(e)
  } finally { checking.value = false }
}
function refresh() { void loadStatus(); void plans.load() }

// Clear each flag when its read starts. A change during that read queues one
// more refresh, without cancelling pagination or interrupting an open editor.
watchEffect(() => {
  if (pending.plans && !planLoading.value && !editing.value && !removing.value && !saving.value) void plans.load()
  if (pending.history && opened.value && !historyLoading.value) void history(opened.value, historyPage.value, true)
  if (pending.status && !checking.value) void loadStatus()
})

let subscription: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
function disconnect() {
  subscription?.abort()
  clearTimeout(timer)
  pending.plans = false
  pending.history = false
  pending.status = false
}
function syncVisibility() {
  disconnect()
  if (document.hidden) return
  subscription = new AbortController()
  const { signal } = subscription
  let cursor: DubiasCursor | undefined
  let lastSync = 0
  let retry = 3000
  async function poll() {
    // Acquire the cursor before reading snapshots so changes during the first
    // load are visible to the next request. Reconnect from scratch on error.
    const next = await dubiasAPI.changes(cursor, signal).catch(() => undefined)
    if (signal.aborted) return
    const now = Date.now()
    // Notifications are process-local. Reconcile writes by other instances,
    // expired leases, template expiry and Codex version changes less frequently.
    const sync = !cursor || !next || now - lastSync >= 60000
    if (sync) lastSync = now
    const plansChanged = sync || next?.plans !== cursor?.plans
    if (plansChanged || planError.value) pending.plans = view.value === 'plans'
    if ((!props.effects && plansChanged) || historyError.value) pending.history = !!opened.value
    if (sync || (!props.effects && next?.references !== cursor?.references) || next?.template !== cursor?.template || statusError.value) pending.status = true
    cursor = next
    // Bound request frequency even if writes arrive in rapid bursts.
    timer = setTimeout(poll, next ? 500 : retry)
    retry = next ? 3000 : Math.min(30000, retry * 2)
  }
  void poll()
}
onMounted(() => {
  syncVisibility()
  document.addEventListener('visibilitychange', syncVisibility)
})
onBeforeUnmount(() => {
  disconnect()
  document.removeEventListener('visibilitychange', syncVisibility)
  historyRequest++
})
</script>

<style scoped>
.action { @apply rounded px-1 py-2 hover:bg-gray-100 disabled:opacity-40 dark:hover:bg-dark-700; }
</style>
