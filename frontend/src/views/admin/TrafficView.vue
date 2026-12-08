<template>
  <AppLayout>
    <div class="space-y-6">
      <header class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 class="text-2xl font-bold text-gray-900 dark:text-white">{{ t('traffic.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('traffic.description') }}</p>
        </div>
        <button class="btn btn-secondary" :disabled="loading" @click="load()">{{ t(loading ? 'traffic.loading' : 'traffic.refresh') }}</button>
      </header>
      <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ error }}</p>
      <p v-if="summary?.stale" role="status" class="rounded-xl bg-amber-50 p-4 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ t('traffic.stale') }}</p>
      <div v-if="!summary && loading" class="flex justify-center py-12"><LoadingSpinner /></div>
      <template v-if="summary">
        <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <article v-for="card in cards" :key="card.key" class="card p-5">
            <p class="text-sm text-gray-500 dark:text-gray-400">{{ card.title }}</p>
            <p class="mt-2 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ formatTrafficBytes(card.received + card.sent) }}</p>
            <dl class="mt-4 space-y-2 text-sm">
              <div class="flex justify-between gap-3"><dt class="text-gray-500 dark:text-gray-400">{{ t('traffic.received') }}</dt><dd class="tabular-nums text-blue-600 dark:text-blue-400">{{ formatTrafficBytes(card.received) }}</dd></div>
              <div class="flex justify-between gap-3"><dt class="text-gray-500 dark:text-gray-400">{{ t('traffic.sent') }}</dt><dd class="tabular-nums text-emerald-600 dark:text-emerald-400">{{ formatTrafficBytes(card.sent) }}</dd></div>
            </dl>
          </article>
        </div>
        <div class="space-y-1 text-xs text-gray-500 dark:text-gray-400">
          <p>{{ t('traffic.refreshHint') }}</p>
          <p>{{ t('traffic.timezone') }}: {{ summary.timezone }} · {{ t('traffic.updated') }}: {{ summary.updated_at ? formatTime(summary.updated_at) : t('traffic.pending') }}</p>
          <p>{{ t('traffic.started') }}: {{ formatTime(summary.started_at) }}</p>
        </div>
        <section class="card space-y-5 p-5">
          <div class="flex flex-wrap items-end justify-between gap-4">
            <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('traffic.trend') }}</h2>
            <form class="flex flex-wrap items-end gap-3" @submit.prevent="applyDates">
              <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('traffic.startDate') }}<input v-model="startDate" data-testid="start-date" type="date" required :max="summary.today" class="input mt-1 block" /></label>
              <label class="text-xs text-gray-500 dark:text-gray-400">{{ t('traffic.endDate') }}<input v-model="endDate" data-testid="end-date" type="date" required :max="summary.today" class="input mt-1 block" /></label>
              <button type="submit" class="btn btn-secondary">{{ t('traffic.apply') }}</button>
            </form>
          </div>
          <p v-if="trend?.points.some(point => point.bytes === null)" class="text-xs text-gray-500 dark:text-gray-400">{{ t('traffic.historyNotice') }}</p>
          <div class="h-72"><Line :data="chartData" :options="chartOptions" :aria-label="t('traffic.trend')" role="img" /></div>
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('traffic.scope') }}</p>
        </section>
        <section class="card overflow-hidden">
          <div class="flex flex-wrap items-center justify-between gap-3 p-5">
            <div><h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('traffic.accounts') }}</h2><p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('traffic.accountHint') }}</p></div>
            <input v-model="search" data-testid="account-search" type="search" :aria-label="t('traffic.search')" :placeholder="t('traffic.search')" maxlength="200" class="input w-full sm:w-64" />
          </div>
          <div class="overflow-x-auto">
            <table class="w-full min-w-[520px] text-left text-sm">
              <thead class="bg-gray-50 text-gray-500 dark:bg-dark-800 dark:text-gray-400"><tr><th class="px-5 py-3">{{ t('traffic.account') }}</th><th class="px-5 py-3 text-right">{{ t('traffic.upstreamSent') }}</th><th class="px-5 py-3 text-right">{{ t('traffic.upstreamReceived') }}</th><th class="px-5 py-3 text-right">{{ t('traffic.total') }}</th></tr></thead>
              <tbody class="divide-y divide-gray-100 text-gray-900 dark:divide-dark-600 dark:text-gray-100">
                <tr v-for="account in accounts?.items ?? []" :key="account.account_id">
                  <td class="px-5 py-3"><span>{{ account.account_name }}</span><span class="ml-2 text-xs text-gray-400">#{{ account.account_id }}<template v-if="account.deleted"> · {{ t('traffic.deleted') }}</template></span></td>
                  <td class="px-5 py-3 text-right tabular-nums">{{ formatTrafficBytes(account.upstream_sent_bytes) }}</td><td class="px-5 py-3 text-right tabular-nums">{{ formatTrafficBytes(account.upstream_received_bytes) }}</td><td class="px-5 py-3 text-right font-medium tabular-nums">{{ formatTrafficBytes(account.upstream_sent_bytes + account.upstream_received_bytes) }}</td>
                </tr>
                <tr v-if="!accounts?.items.length"><td colspan="4" class="px-5 py-10 text-center text-gray-500">{{ t(trend?.points.every(point => point.bytes === null) ? 'traffic.noHistory' : 'traffic.emptyAccounts') }}</td></tr>
              </tbody>
            </table>
          </div>
          <div class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 px-5 py-4 text-sm dark:border-dark-600">
            <span class="text-gray-500">{{ t('traffic.pagination', { page, pages, total: accounts?.total ?? 0 }) }}</span>
            <div class="flex gap-2"><button class="btn btn-secondary" :disabled="page <= 1 || loading" @click="changePage(-1)">{{ t('traffic.previous') }}</button><button class="btn btn-secondary" :disabled="page >= pages || loading" @click="changePage(1)">{{ t('traffic.next') }}</button></div>
          </div>
        </section>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Line } from 'vue-chartjs'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, type ChartOptions } from 'chart.js'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { trafficAPI, type TrafficSummary, type TrafficTrend, type TrafficAccounts, type TrafficBytes } from '@/api/admin/traffic'
import { formatTrafficBytes } from '@/utils/traffic'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend)
const { t, locale } = useI18n()
const summary = ref<TrafficSummary | null>(null)
const trend = ref<TrafficTrend | null>(null)
const accounts = ref<TrafficAccounts | null>(null)
const loading = ref(false)
const error = ref('')
const startDate = ref('')
const endDate = ref('')
const appliedDates = ref({ start_date: '', end_date: '' })
const search = ref('')
const page = ref(1)
const pages = computed(() => Math.max(1, Math.ceil((accounts.value?.total ?? 0) / 20)))
let generation = 0
let timer: ReturnType<typeof setInterval> | undefined
let searchTimer: ReturnType<typeof setTimeout> | undefined
const cards = computed(() => {
  if (!summary.value) return []
  return (['today', 'month'] as const).flatMap(period => {
    const bytes = summary.value![`${period}_bytes`]
    return (['client', 'upstream'] as const).map(side => ({
      key: `${period}-${side}`,
      title: `${t(`traffic.${period}`)} · ${t(`traffic.${side}`)}`,
      received: bytes[`${side}_received_bytes`], sent: bytes[`${side}_sent_bytes`]
    }))
  })
})
const series: { key: keyof TrafficBytes; label: string; color: string }[] = [
  { key: 'client_received_bytes', label: 'clientReceived', color: '#3b82f6' },
  { key: 'client_sent_bytes', label: 'clientSent', color: '#10b981' },
  { key: 'upstream_received_bytes', label: 'upstreamReceived', color: '#8b5cf6' },
  { key: 'upstream_sent_bytes', label: 'upstreamSent', color: '#f59e0b' }
]
const chartData = computed(() => ({
  labels: trend.value?.points.map(point => point.date) ?? [],
  datasets: series.map(series => ({ label: t(`traffic.${series.label}`), borderColor: series.color, backgroundColor: series.color,
    data: trend.value?.points.map(point => point.bytes?.[series.key] ?? null) ?? [], pointRadius: 2, borderWidth: 2, spanGaps: false }))
}))
const chartOptions = computed<ChartOptions<'line'>>(() => ({
  responsive: true, maintainAspectRatio: false,
  interaction: { mode: 'index', intersect: false },
  scales: { y: { beginAtZero: true, ticks: { callback: value => formatTrafficBytes(Number(value)) } } },
  plugins: { legend: { position: 'bottom' }, tooltip: { callbacks: { label: item => `${item.dataset.label}: ${formatTrafficBytes(item.parsed.y ?? 0)}` } } }
}))
function formatTime(value: string): string {
  return new Date(value).toLocaleString(locale.value === 'zh' ? 'zh-CN' : 'en-US', { timeZone: summary.value?.timezone })
}
async function load(): Promise<void> {
  const current = ++generation
  loading.value = true
  try {
    const params = { start_date: appliedDates.value.start_date || undefined, end_date: appliedDates.value.end_date || undefined, search: search.value.trim(), page: page.value, page_size: 20 }
    const [nextSummary, nextTrend, nextAccounts] = await Promise.all([trafficAPI.summary(), trafficAPI.trend(params), trafficAPI.accounts(params)])
    if (current !== generation) return
    const lastPage = Math.max(1, Math.ceil(nextAccounts.total / 20))
    if (page.value > lastPage) {
      page.value = lastPage
      await load()
      return
    }
    summary.value = nextSummary
    trend.value = nextTrend
    accounts.value = nextAccounts
    if (!appliedDates.value.start_date) {
      startDate.value = nextTrend.start_date
      endDate.value = nextTrend.end_date
      appliedDates.value = { start_date: nextTrend.start_date, end_date: nextTrend.end_date }
    }
    error.value = ''
  } catch {
    if (current === generation) error.value = t('traffic.loadError')
  } finally {
    if (current === generation) loading.value = false
  }
}
function applyDates(): void {
  const days = (Date.parse(endDate.value) - Date.parse(startDate.value)) / 86400000
  if (!Number.isFinite(days) || days < 0 || days > 365 || endDate.value > (summary.value?.today ?? '')) {
    error.value = t('traffic.invalidRange')
    return
  }
  appliedDates.value = { start_date: startDate.value, end_date: endDate.value }
  page.value = 1
  void load()
}
function changePage(delta: number): void {
  page.value += delta
  void load()
}
watch(search, () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    page.value = 1
    void load()
  }, 300)
})
onMounted(() => {
  void load()
  timer = setInterval(() => {
    if (!loading.value && !document.hidden) void load()
  }, 15000)
})
onUnmounted(() => {
  generation++
  clearInterval(timer)
  clearTimeout(searchTimer)
})
</script>
