<template>
  <div class="space-y-2 text-sm text-gray-800 dark:text-gray-200">
    <div v-for="item in sorted" :key="item.sample" class="rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-600 dark:bg-dark-800">
      <div class="flex flex-wrap items-center gap-2">
        <span class="rounded-md px-2 py-0.5 text-xs font-semibold" :class="item.sample ? 'bg-blue-100 text-blue-800 dark:bg-blue-500/20 dark:text-blue-300' : 'bg-purple-100 text-purple-800 dark:bg-purple-500/20 dark:text-purple-300'">
          {{ item.sample ? t(fp + 'sample', { index: item.sample }) : t(fp + 'preliminary') }}
        </span>
        <strong v-if="item.sample" class="break-all text-cyan-700 dark:text-cyan-300">{{ item.candidate || t(fp + 'noCandidate') }}</strong>
        <span v-if="item.elapsed_ms != null" class="ml-auto text-xs tabular-nums text-gray-500 dark:text-gray-400">{{ item.elapsed_ms }} ms</span>
      </div>
      <div class="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums text-gray-500 dark:text-gray-400">
        <span v-if="item.expected">{{ t(fp + 'numbers', { parsed: item.parsed ?? 0, expected: item.expected }) }}</span>
        <span>{{ t(ns + 'input') }} {{ item.input_tokens ?? t(fp + 'missing') }}</span>
        <span :class="item.cached_tokens == null ? '' : item.cached_tokens > 0 ? 'text-emerald-700 dark:text-emerald-400' : 'text-orange-700 dark:text-orange-400'">
          {{ t(ns + 'cache') }} {{ item.cached_tokens ?? t(fp + 'missing') }}
        </span>
      </div>
    </div>
    <template v-if="ranking">
      <p v-if="ranking.decision !== 'scored' || !ranking.results.length" class="text-amber-700 dark:text-amber-400">
        {{ ranking.decision === 'not_model' ? t(fp + 'notModel') : t(fp + 'insufficient', { count: ranking.used_outputs }) }}
      </p>
      <div v-else class="space-y-2 rounded-xl border border-cyan-500/30 bg-cyan-500/5 p-3">
        <p v-if="disagree" class="text-amber-700 dark:text-amber-400">{{ t(fp + 'disagreement') }}</p>
        <p class="text-xs font-semibold text-cyan-800 dark:text-cyan-300">{{ t(fp + 'ranking', { family: ranking.family, date: ranking.built_at.slice(0, 10) }) }}</p>
        <div v-for="(row, i) in ranking.results" :key="i" class="space-y-1 tabular-nums">
          <p class="flex justify-between gap-3 break-all" :class="{ 'font-semibold': !i }">
            <span>{{ i + 1 }}. {{ row.display_name }}</span>
            <span v-if="row.probability != null">{{ (row.probability * 100).toFixed(2) }}%</span>
          </p>
          <div v-if="row.probability != null" class="h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
            <div class="h-full rounded-full" :class="['bg-cyan-500', 'bg-blue-500', 'bg-violet-500'][i]" :style="{ width: row.probability * 100 + '%' }" />
          </div>
        </div>
      </div>
    </template>
    <div v-if="error" class="space-y-2 break-words rounded-xl border border-rose-500/30 bg-rose-50 p-3 text-rose-800 dark:bg-rose-950/40 dark:text-rose-200">
      <p class="font-semibold [overflow-wrap:anywhere]">{{ error }}</p>
      <dl v-if="diagnostic" class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-xs">
        <template v-for="[label, value] in fields" :key="label"><dt>{{ label }}</dt><dd class="break-all font-mono">{{ value }}</dd></template>
      </dl>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FingerprintSample, FingerprintResult, TestDiagnostic } from '@/api/admin/dubias'
const props = defineProps<{
  samples?: FingerprintSample[]
  ranking?: FingerprintResult
  diagnostic?: TestDiagnostic
  error?: string
  fingerprint?: boolean
}>()
const { t } = useI18n()
const ns = 'admin.accounts.dubias.'
const fp = 'admin.accounts.openai.fingerprint.'
const sorted = computed(() => [...(props.samples ?? [])].sort((a, b) => a.sample - b.sample))
const disagree = computed(() => new Set(sorted.value.map(s => s.family).filter(Boolean)).size > 1)
const fields = computed(() => {
  const d = props.diagnostic
  if (!d) return []
  const rows: [string, string | undefined][] = [
    [t(ns + 'stage'), t(ns + d.stage)], ['HTTP', d.http_status?.toString()],
    [t(ns + 'type'), d.error_type], [t(ns + 'code'), d.code],
    [t(ns + 'elapsed'), d.elapsed_ms + ' ms'], ['Retry-After', d.retry_after],
    [t(ns + 'reset'), d.reset], ['Request ID', d.request_id]
  ]
  if (props.fingerprint) rows.unshift([d.sample ? t(fp + 'sample', { index: d.sample }) : t(fp + 'preliminary'), t(ns + 'completed', { count: d.completed })])
  return rows.filter(([, value]) => value != null && value !== '')
})
</script>
