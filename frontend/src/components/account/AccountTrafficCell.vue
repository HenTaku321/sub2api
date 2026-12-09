<template>
  <div class="whitespace-nowrap text-xs tabular-nums" :title="hint">
    <template v-if="stats">
      <div class="flex items-center gap-2">
        <span class="text-gray-500 dark:text-gray-400">{{ t('traffic.today') }}</span>
        <span class="inline-flex items-center gap-1">
          <Icon name="arrowDown" size="sm" class="h-3.5 w-3.5 text-blue-500 dark:text-blue-400" aria-hidden="true" />
          {{ formatTrafficBytes(stats.today_bytes.upstream_received_bytes) }}
        </span>
        <span class="inline-flex items-center gap-1">
          <Icon name="arrowUp" size="sm" class="h-3.5 w-3.5 text-orange-500 dark:text-orange-400" aria-hidden="true" />
          {{ formatTrafficBytes(stats.today_bytes.upstream_sent_bytes) }}
        </span>
      </div>
      <div class="mt-1 flex items-center gap-2">
        <span class="text-gray-500 dark:text-gray-400">{{ t('traffic.month') }}</span>
        <span class="inline-flex items-center gap-1">
          <Icon name="arrowDown" size="sm" class="h-3.5 w-3.5 text-blue-500 dark:text-blue-400" aria-hidden="true" />
          {{ formatTrafficBytes(stats.month_bytes.upstream_received_bytes) }}
        </span>
        <span class="inline-flex items-center gap-1">
          <Icon name="arrowUp" size="sm" class="h-3.5 w-3.5 text-orange-500 dark:text-orange-400" aria-hidden="true" />
          {{ formatTrafficBytes(stats.month_bytes.upstream_sent_bytes) }}
        </span>
      </div>
    </template>
    <span v-else class="text-gray-400">{{ loading ? t('traffic.loading') : '—' }}</span>
    <div v-if="error || stale" class="mt-1 text-amber-600 dark:text-amber-400">
      {{ t(error ? 'traffic.loadError' : 'traffic.staleShort') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { AccountTraffic } from '@/api/admin/traffic'
import { formatTrafficBytes } from '@/utils/traffic'

const props = defineProps<{
  stats?: AccountTraffic
  loading?: boolean
  error?: boolean
  stale?: boolean
  startedAt?: string
  timezone?: string
}>()
const { t } = useI18n()
const hint = computed(() => [
  t('traffic.accountHint'),
  t('traffic.scope'),
  props.startedAt ? `${t('traffic.started')}: ${props.startedAt}` : '',
  props.timezone
].filter(Boolean).join('\n'))
</script>
