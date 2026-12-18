<template>
  <div class="cursor-default bg-gray-50/80 px-3 py-2 text-xs text-gray-600 dark:bg-dark-900 dark:text-gray-300 sm:pl-8" @click.stop>
    <div class="sticky left-3 max-w-[min(92vw,70rem)] border-l-2 border-gray-200 pl-3 dark:border-dark-600">
      <div class="mb-1 flex flex-wrap items-center gap-x-4 gap-y-1 text-gray-500 dark:text-gray-400">
        <span>{{ t('admin.ops.errorLog.attempts') }} · {{ events.length }}</span>
        <span v-if="elapsed">{{ t('admin.ops.errorLog.elapsed') }} {{ elapsed }}s</span>
        <span>{{ t('admin.ops.errorLog.switches') }} {{ accountChanges(row) }}</span>
        <span v-if="events[0]?.dropped_earlier_attempts">{{ t('admin.ops.errorDetail.dropped', { count: events[0].dropped_earlier_attempts }) }}</span>
      </div>
      <div v-for="group in groups" :key="group.index" class="relative border-t border-gray-200/70 py-1.5 dark:border-dark-700">
        <span class="absolute -left-[14px] top-4 w-2.5 border-t-2 border-gray-200 dark:border-dark-600" />
        <div v-for="(a, i) in expanded.has(group.index) ? group.items : [group.last]" :key="i"
          class="flex flex-wrap items-baseline gap-x-2 gap-y-1 rounded px-2 py-1" :class="{ 'bg-amber-100 dark:bg-amber-900/40': matches(a) }">
          <time v-if="a.at_unix_ms" class="font-mono text-gray-500 dark:text-gray-400">{{ clock(a.at_unix_ms) }}</time>
          <strong v-if="a.account_id" class="break-all">#{{ a.account_id }} {{ a.account_name }}</strong>
          <span v-if="a.upstream_model" class="break-all text-gray-500 dark:text-gray-400">{{ a.upstream_model }}</span>
          <b class="rounded bg-red-100 px-1.5 font-mono text-red-700 dark:bg-red-950 dark:text-red-300">{{ a.upstream_status_code || a.kind || '—' }}</b>
          <button v-if="i === 0 && group.items.length > 1" type="button" class="rounded bg-primary-100 px-1.5 font-semibold text-primary-700 dark:bg-primary-900 dark:text-primary-200"
            :aria-expanded="expanded.has(group.index)" :title="t('admin.ops.errorLog.expandGroup')" @click="toggle(group.index)">
            ×{{ group.items.length }} {{ expanded.has(group.index) ? '▴' : '▾' }}
          </button>
          <span class="min-w-0 flex-[1_1_16rem] whitespace-normal break-words [overflow-wrap:anywhere]">{{ a.message || '—' }}</span>
          <div v-if="a.decision" class="flex flex-wrap gap-1.5 text-primary-700 dark:text-primary-300">
            <span>{{ t('admin.ops.errorDetail.actions.' + a.decision.action) }}</span>
            <span v-if="a.decision.retry_count">{{ a.decision.retry_count }}{{ (a.decision.retry_limit || 0) > 0 ? '/' + a.decision.retry_limit : '' }}</span>
            <span v-if="a.decision.switch_count">{{ a.decision.switch_count }}/{{ a.decision.max_switches }}</span>
            <span v-if="a.decision.budget_ms">{{ t('admin.ops.errorDetail.budget') }} {{ Math.ceil(a.decision.budget_ms / 1000) }}s</span>
            <span v-if="a.decision.retry_after_ms">Retry-After {{ a.decision.retry_after_ms / 1000 }}s</span>
            <strong v-if="a.decision.next_account_id">→ #{{ a.decision.next_account_id }}</strong>
            <template v-else-if="a === last && ['retry', 'switch'].includes(a.decision.action)">
              <span v-if="row.outcome !== 'live'">{{ t('admin.ops.errorDetail.noNextAttempt') }}</span>
              <strong v-else-if="remaining">{{ t('admin.ops.errorLog.waiting') }} {{ remaining }}s</strong>
            </template>
            <span v-if="a.decision.delay_ms && (a !== last || row.outcome !== 'live')">{{ t('admin.ops.errorDetail.delay') }} {{ a.decision.delay_ms / 1000 }}s</span>
          </div>
        </div>
      </div>
      <div v-if="row.outcome === 'recovered' && last?.decision?.next_account_id" class="pt-1 font-medium text-emerald-700 dark:text-emerald-400">
        ✓ {{ t('admin.ops.errorLog.recoveredOn') }} #{{ last.decision.next_account_id }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpsErrorLog, OpsUpstreamErrorEvent } from '@/api/admin/ops'
import { accountChanges, groupAttempts } from '@/utils/opsAttempts'

const props = defineProps<{ row: OpsErrorLog; now: number; account?: number | null; status?: number | null; query?: string }>()
const { t } = useI18n()
const events = computed(() => props.row.attempts || [])
const groups = computed(() => groupAttempts(events.value))
const last = computed(() => events.value[events.value.length - 1])
const remaining = computed(() => Math.max(0, Math.ceil(((last.value?.at_unix_ms || 0) + (last.value?.decision?.delay_ms || 0) - props.now) / 1000)))
const elapsed = computed(() => {
  const first = events.value[0]
  const start = first?.started_at_ms || first?.at_unix_ms
  const end = props.row.outcome === 'live' ? props.now : Date.parse(props.row.created_at)
  return start && end >= start ? ((end - start) / 1000).toFixed(1) : ''
})
const expanded = reactive(new Set<number>())
function toggle(i: number) {
  if (expanded.has(i)) expanded.delete(i)
  else expanded.add(i)
}
const clock = (ms: number) => new Date(ms).toLocaleTimeString(undefined, { hour12: false })
function matches(a: OpsUpstreamErrorEvent) {
  return (props.account || props.status != null || props.query) && (!props.account || props.account === a.account_id)
    && (props.status == null || props.status === a.upstream_status_code)
    && (!props.query || a.message?.toLowerCase().includes(props.query.toLowerCase()))
}
</script>
