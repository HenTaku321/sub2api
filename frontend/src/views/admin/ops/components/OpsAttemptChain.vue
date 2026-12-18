<template>
  <button type="button" class="chain" :aria-expanded="open" :aria-label="label" :title="label">
    <span v-if="row.attempts?.[0]?.dropped_earlier_attempts" aria-hidden="true">…</span>
    <template v-for="(group, index) in visible" :key="group?.index ?? 'more'">
      <span v-if="!group">…</span>
      <template v-else>
        <span v-if="index && visible[index - 1]" aria-hidden="true">→</span>
        <span class="code" :class="[badge(group.last.upstream_status_code), { 'ring-2 ring-amber-400': matchesAttempt(group.last, props) }]"
          :title="group.last.message || group.last.kind">
          {{ group.last.upstream_status_code || '—' }}<small v-if="group.items.length > 1">×{{ group.items.length }}</small>
        </span>
      </template>
    </template>
    <span v-if="!groups.length" class="code" :class="badge(row.status_code)">{{ row.status_code || '—' }}</span>
    <template v-if="row.outcome === 'recovered'">
      <span aria-hidden="true">→</span>
      <span class="code success" :title="t('admin.ops.errorLog.recovered')">✓</span>
    </template>
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpsErrorLog } from '@/api/admin/ops'
import { groupAttempts, matchesAttempt } from '@/utils/opsAttempts'

const props = defineProps<{ row: OpsErrorLog; open: boolean; account?: number | null; status?: number | null; query?: string }>()
const { t } = useI18n()
const groups = computed(() => groupAttempts(props.row.attempts || []))
const visible = computed(() => {
  const list = groups.value
  return list.length > 3 ? [list[0], null, list[list.length - 1]] : list
})
const label = computed(() => {
  const codes = groups.value.map(g => (g.last.upstream_status_code || g.last.kind || '—') + (g.items.length > 1 ? ' ×' + g.items.length : ''))
  if (!codes.length) codes.push(String(props.row.status_code || '—'))
  if (props.row.outcome === 'recovered') codes.push(t('admin.ops.errorLog.recovered'))
  return t('admin.ops.errorLog.attempts') + ' · ' + codes.join(' → ')
})

function badge(code = 0) {
  if (code >= 500) return 'bg-red-100 text-red-800 dark:bg-red-400/15 dark:text-red-300'
  if (code === 429) return 'bg-violet-100 text-violet-800 dark:bg-violet-400/15 dark:text-violet-300'
  if (code >= 400) return 'bg-amber-100 text-amber-800 dark:bg-amber-400/15 dark:text-amber-300'
  return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}
</script>

<style scoped>
.chain { @apply flex max-w-full flex-wrap items-center gap-1 text-xs text-gray-500 dark:text-gray-400; }
.code { @apply inline-flex items-baseline gap-1 rounded px-1.5 py-0.5 font-mono text-xs font-semibold; }
.success { @apply bg-emerald-100 text-emerald-800 dark:bg-emerald-400/15 dark:text-emerald-300; }
</style>
