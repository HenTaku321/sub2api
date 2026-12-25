<template>
  <div class="space-y-2 text-sm text-gray-800 dark:text-gray-200">
    <p v-if="codexContext" class="text-xs text-gray-600 dark:text-gray-300">{{ fingerprintContextLabel(codexContext, t) }}</p>
    <div v-for="item in sorted" :key="item.sample" class="rounded-xl border p-3"
      :class="item.error ? 'border-rose-500/30 bg-rose-50 dark:bg-rose-950/40' : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'">
      <div class="flex flex-wrap items-center gap-2">
        <span class="rounded-md px-2 py-0.5 text-xs font-semibold" :class="item.sample ? 'bg-blue-100 text-blue-800 dark:bg-blue-500/20 dark:text-blue-300' : 'bg-purple-100 text-purple-800 dark:bg-purple-500/20 dark:text-purple-300'">
          {{ item.sample ? t(fp + 'sample', { index: item.sample }) : t(fp + 'preliminary') }}
        </span>
        <strong v-if="item.error" class="text-rose-700 dark:text-rose-300">{{ t(fp + 'sampleFailed') }}</strong>
        <strong v-else-if="item.sample" class="break-all text-cyan-700 dark:text-cyan-300">{{ item.candidate || t(fp + 'noCandidate') }}</strong>
        <span v-if="item.elapsed_ms != null" class="ml-auto text-xs tabular-nums text-gray-500 dark:text-gray-400">{{ item.elapsed_ms }} ms</span>
        <button
          v-if="canRetry && item.error && item.sample > 0"
          type="button"
          class="inline-flex items-center gap-1 rounded-lg border border-rose-300 bg-white px-2 py-1 text-xs font-medium text-rose-700 hover:bg-rose-100 disabled:cursor-not-allowed disabled:opacity-60 dark:border-rose-400/40 dark:bg-dark-800 dark:text-rose-200 dark:hover:bg-rose-900/50"
          :disabled="retryingSample != null"
          :title="t(fp + 'retryHint')"
          @click="emit('retry', item.sample)"
        >
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': retryingSample === item.sample }" />
          {{ t(fp + (retryingSample === item.sample ? 'retrying' : 'retrySample')) }}
        </button>
      </div>
      <div v-if="!item.error || item.input_tokens != null || item.cached_tokens != null" class="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums text-gray-500 dark:text-gray-400">
        <span v-if="!item.error && item.expected">{{ t(fp + 'numbers', { parsed: item.parsed ?? 0, expected: item.expected }) }}</span>
        <span>{{ t(ns + 'input') }} {{ item.input_tokens ?? t(fp + 'missing') }}</span>
        <span :class="item.cached_tokens == null ? '' : item.cached_tokens > 0 ? 'text-emerald-700 dark:text-emerald-400' : 'text-orange-700 dark:text-orange-400'">
          {{ t(ns + 'cache') }} {{ item.cached_tokens ?? t(fp + 'missing') }}
        </span>
      </div>
      <div v-if="item.error" class="mt-2 text-xs text-rose-800 [overflow-wrap:anywhere] dark:text-rose-200">
        <details v-if="item.diagnostic">
          <summary class="cursor-pointer">{{ item.error }}</summary>
          <dl class="mt-2 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
            <template v-for="[label, value] in diagnosticFields(item.diagnostic, true)" :key="label">
              <dt>{{ label }}</dt><dd class="break-all font-mono">{{ value }}</dd>
            </template>
          </dl>
        </details>
        <p v-else>{{ item.error }}</p>
      </div>
    </div>
    <template v-if="ranking">
      <p v-if="!rankingTitle" class="text-amber-700 dark:text-amber-400">
        {{ ranking.decision === 'not_model' ? t(fp + 'notModel') : t(fp + 'insufficient', { count: ranking.used_outputs }) }}
      </p>
      <div v-else class="space-y-2 rounded-xl border border-cyan-500/30 bg-cyan-500/5 p-3">
        <p v-if="disagree" class="text-amber-700 dark:text-amber-400">{{ t(fp + 'disagreement') }}</p>
        <p class="text-xs font-semibold" :class="ranking.decision === 'partial' ? 'text-amber-700 dark:text-amber-300' : 'text-cyan-800 dark:text-cyan-300'">{{ rankingTitle }}</p>
        <div v-for="(row, i) in ranking.results" :key="i" class="space-y-1 tabular-nums">
          <p class="flex justify-between gap-3 break-all" :class="{ 'font-semibold': !i }">
            <span>{{ i + 1 }}. {{ row.display_name }}</span>
            <span v-if="ranking.decision === 'scored' && row.probability != null">{{ (row.probability * 100).toFixed(2) }}%</span>
          </p>
          <div v-if="ranking.decision === 'scored' && row.probability != null" class="h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
            <div class="h-full rounded-full" :class="['bg-cyan-500', 'bg-blue-500', 'bg-violet-500'][i]" :style="{ width: row.probability * 100 + '%' }" />
          </div>
        </div>
      </div>
    </template>
    <p v-if="error && sampleErrorReported" class="text-rose-700 dark:text-rose-300">{{ t(fp + 'insufficient', { count: 0 }) }}</p>
    <div v-else-if="error" class="space-y-2 break-words rounded-xl border border-rose-500/30 bg-rose-50 p-3 text-rose-800 dark:bg-rose-950/40 dark:text-rose-200">
      <p class="font-semibold [overflow-wrap:anywhere]">{{ error }}</p>
      <dl v-if="diagnostic" class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-xs">
        <template v-for="[label, value] in diagnosticFields(diagnostic)" :key="label"><dt>{{ label }}</dt><dd class="break-all font-mono">{{ value }}</dd></template>
      </dl>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Icon } from '@/components/icons'
import type { DubiasContext, FingerprintSample, FingerprintResult, TestDiagnostic } from '@/api/admin/dubias'
import { fingerprintContextLabel, fingerprintRankingTitle } from '@/utils/dubias'
const props = defineProps<{
  codexContext?: DubiasContext
  samples?: FingerprintSample[]
  ranking?: FingerprintResult
  diagnostic?: TestDiagnostic
  error?: string
  fingerprint?: boolean
  canRetry?: boolean
  retryingSample?: number
}>()
const emit = defineEmits<{ retry: [sample: number] }>()
const { t } = useI18n()
const ns = 'admin.accounts.dubias.'
const fp = 'admin.accounts.openai.fingerprint.'
const sorted = computed(() => [...(props.samples ?? [])].sort((a, b) => a.sample - b.sample))
const rankingTitle = computed(() => props.ranking && fingerprintRankingTitle(props.ranking, t))
const sampleErrorReported = computed(() => sorted.value.some(s => s.error && s.sample === props.diagnostic?.sample))
const disagree = computed(() => new Set(sorted.value.map(s => s.family).filter(Boolean)).size > 1)
const diagnosticFields = (d: TestDiagnostic, inline = false) => {
  const rows: [string, string | undefined][] = [
    [t(ns + 'stage'), t(ns + d.stage)], ['HTTP', d.http_status?.toString()],
    [t(ns + 'type'), d.error_type], [t(ns + 'code'), d.code],
    [t(ns + 'elapsed'), inline ? undefined : d.elapsed_ms + ' ms'], ['Retry-After', d.retry_after],
    [t(ns + 'reset'), d.reset], ['Request ID', d.request_id]
  ]
  if (!inline && props.fingerprint) rows.unshift([d.sample ? t(fp + 'sample', { index: d.sample }) : t(fp + 'preliminary'), t(ns + 'completed', { count: d.completed })])
  return rows.filter(([, value]) => value != null && value !== '')
}
</script>
