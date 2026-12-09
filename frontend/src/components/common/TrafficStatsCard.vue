<template>
  <div class="card flex items-center gap-3 p-4" data-testid="traffic-stats-card">
    <div class="rounded-lg bg-sky-100 p-2 dark:bg-sky-900/30">
      <Icon name="arrowsUpDown" size="md" class="text-sky-600 dark:text-sky-400" :stroke-width="2" />
    </div>
    <div class="min-w-0 flex-1">
      <p class="mb-1 text-xs font-medium text-gray-500 dark:text-gray-400">{{ title || t('traffic.column') }}</p>
      <RequestTrafficCell :row="traffic || {}" :hint="hint || t('traffic.statsHint')" />
      <p v-if="description" class="mt-1 text-xs text-gray-400">{{ description }}</p>
      <p v-if="stale" class="text-xs text-amber-600 dark:text-amber-400">{{ t('traffic.staleShort') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import RequestTrafficCell from '@/components/common/RequestTrafficCell.vue'
import type { UsageTraffic } from '@/types'
defineProps<{ traffic?: UsageTraffic | null; title?: string; description?: string; hint?: string; stale?: boolean }>()
const { t } = useI18n()
</script>
