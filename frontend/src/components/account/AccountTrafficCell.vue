<template>
  <div class="whitespace-nowrap text-xs tabular-nums" :title="hint">
    <template v-if="stats">
      <div>
        <span class="text-gray-500">{{ t('traffic.today') }}</span>
        ↓ {{ formatTrafficBytes(stats.today_bytes.upstream_received_bytes) }}
        ↑ {{ formatTrafficBytes(stats.today_bytes.upstream_sent_bytes) }}
      </div>
      <div class="mt-1">
        <span class="text-gray-500">{{ t('traffic.month') }}</span>
        ↓ {{ formatTrafficBytes(stats.month_bytes.upstream_received_bytes) }}
        ↑ {{ formatTrafficBytes(stats.month_bytes.upstream_sent_bytes) }}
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
