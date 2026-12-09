<template>
  <div class="card flex items-center gap-3 p-4" data-testid="performance-stats-card" :title="t('traffic.rateHint')">
    <div class="rounded-lg bg-violet-100 p-2 dark:bg-violet-900/30">
      <Icon name="bolt" size="md" class="text-violet-600 dark:text-violet-400" :stroke-width="2" />
    </div>
    <div class="min-w-0 flex-1">
      <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('dashboard.performance') }}</p>
      <div class="flex items-baseline gap-2">
        <p class="text-xl font-bold text-gray-900 dark:text-white">{{ formatRate(rpm) }}</p>
        <span class="text-xs text-gray-500 dark:text-gray-400">RPM</span>
      </div>
      <div class="flex items-baseline gap-2">
        <p class="text-sm font-semibold text-violet-600 dark:text-violet-400">{{ formatRate(tpm) }}</p>
        <span class="text-xs text-gray-500 dark:text-gray-400">TPM</span>
      </div>
      <p class="text-xs text-gray-400">{{ t('traffic.recentRate') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
defineProps<{ rpm?: number | null; tpm?: number | null }>()
const { t } = useI18n()
function formatRate(value?: number | null): string {
  if (value == null || !Number.isFinite(value)) return '—'
  if (value >= 1e9) return `${(value / 1e9).toFixed(2)}B`
  if (value >= 1e6) return `${(value / 1e6).toFixed(2)}M`
  if (value >= 1e3) return `${(value / 1e3).toFixed(2)}K`
  return value.toLocaleString()
}
</script>
