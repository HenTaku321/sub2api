<template>
  <div class="whitespace-nowrap text-xs tabular-nums" :title="t('traffic.requestHint')">
    <div>
      <span class="text-gray-500">{{ t('traffic.clientShort') }}</span>
      ↓ {{ formatTrafficBytes(row.client_received_bytes) }} ↑ {{ formatTrafficBytes(row.client_sent_bytes) }}
    </div>
    <div class="mt-1">
      <span class="text-gray-500">{{ t('traffic.upstreamShort') }}</span>
      ↓ {{ formatTrafficBytes(row.upstream_received_bytes) }} ↑ {{ formatTrafficBytes(row.upstream_sent_bytes) }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { formatTrafficBytes } from '@/utils/traffic'
import type { UsageLog } from '@/types'

defineProps<{
  row: Pick<UsageLog, 'client_received_bytes' | 'client_sent_bytes' | 'upstream_received_bytes' | 'upstream_sent_bytes'>
}>()
const { t } = useI18n()
</script>
