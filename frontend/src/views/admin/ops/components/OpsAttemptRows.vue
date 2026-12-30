<template>
  <div class="attempts cursor-default bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-800/60 dark:text-gray-300 md:pl-6" @click.stop>
    <div class="border-l-2 border-primary-300 pl-3 dark:border-primary-700">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 py-1 tabular-nums text-gray-500 dark:text-gray-400 [overflow-wrap:anywhere]">
        <slot />
        <span v-if="events.length" class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.ops.errorLog.attempts') }} · {{ events.length }}</span>
        <span v-if="events[0]?.dropped_earlier_attempts">{{ t('admin.ops.errorDetail.dropped', { count: events[0].dropped_earlier_attempts }) }}</span>
      </div>
      <div v-if="row.message && row.message !== last?.message" class="py-1 text-gray-700 dark:text-gray-200 [overflow-wrap:anywhere]">
        {{ t('admin.ops.errorLog.gatewayMessage') }} · {{ row.message }}
      </div>
      <div v-for="group in groups" :key="group.index" class="relative border-t border-gray-200/70 dark:border-dark-700">
        <span class="absolute -left-[17px] top-3 h-2 w-2 rounded-full bg-primary-500 ring-2 ring-gray-50 dark:ring-dark-800" />
        <div v-for="(a, i) in expanded.has(group.index) ? group.items : [group.last]" :key="i"
          class="flex flex-wrap items-baseline gap-x-2 gap-y-1 rounded py-1.5 [overflow-wrap:anywhere]" :class="{ 'bg-amber-100 dark:bg-amber-900/40': matchesAttempt(a, props) }">
          <time v-if="a.at_unix_ms" class="font-mono tabular-nums text-gray-500 dark:text-gray-400">{{ clock(a.at_unix_ms) }}</time>
          <b class="rounded px-1.5 font-mono" :class="statusCodeBadgeClass(a.upstream_status_code || 0)">{{ a.upstream_status_code || a.kind || '—' }}</b>
          <button v-if="i === 0 && group.items.length > 1" type="button" class="rounded bg-primary-100 px-1.5 font-semibold text-primary-700 dark:bg-primary-900 dark:text-primary-200"
            :aria-expanded="expanded.has(group.index)" :title="t('admin.ops.errorLog.expandGroup')" @click="toggle(group.index)">
            ×{{ group.items.length }} {{ expanded.has(group.index) ? '▴' : '▾' }}
          </button>
          <strong v-if="a.account_id" class="max-w-full truncate font-semibold text-gray-800 dark:text-gray-200 md:max-w-[15rem]" :title="a.account_name">#{{ a.account_id }} {{ a.account_name }}</strong>
          <span v-if="a.upstream_model" class="max-w-full truncate text-gray-500 dark:text-gray-400 md:max-w-[13rem]" :title="a.upstream_model">{{ a.upstream_model }}</span>
          <div class="attempt-message min-w-0 flex-[1_1_16rem] whitespace-normal text-gray-700 dark:text-gray-200">
            <button v-if="row.id > 0 && a.message" type="button" aria-haspopup="dialog"
              class="text-left hover:text-primary-600 hover:underline dark:hover:text-primary-400"
              :title="t('admin.ops.errorLog.details')" @click="emit('openDetail')">{{ a.message }}</button>
            <template v-else>{{ a.message || '—' }}</template>
          </div>
          <div v-if="a.decision" class="flex flex-wrap gap-x-1.5 gap-y-1 tabular-nums text-primary-700 dark:text-primary-300">
            <OpsMatchedRule v-if="a.decision.rule_id" :decision="a.decision" />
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
import OpsMatchedRule from './OpsMatchedRule.vue'
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpsErrorLog } from '@/api/admin/ops'
import { groupAttempts, lastAttempt, matchesAttempt, remainingDelay } from '@/utils/opsAttempts'
import { statusCodeBadgeClass } from '@/utils/errorBadges'

const props = defineProps<{ row: OpsErrorLog; now: number; account?: number | null; status?: number | null; query?: string }>()
const emit = defineEmits<{ (e: 'openDetail'): void }>()
const { t } = useI18n()
const events = computed(() => props.row.attempts || [])
const groups = computed(() => groupAttempts(events.value))
const last = computed(() => lastAttempt(props.row))
const remaining = computed(() => remainingDelay(props.row, props.now))
const expanded = reactive(new Set<number>())
function toggle(i: number) {
  if (expanded.has(i)) expanded.delete(i)
  else expanded.add(i)
}
const clock = (ms: number) => new Date(ms).toLocaleTimeString(undefined, { hour12: false })
</script>

<style scoped>
/* 展开行跟随表格可视区，左右滚动不会把错误原因或重试计划移出视野。 */
@media (min-width: 768px) {
  .attempts {
    position: sticky;
    left: 0;
    width: 100cqi;
    max-width: 100%;
    contain: inline-size;
  }
}
</style>
