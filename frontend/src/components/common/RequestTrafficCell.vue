<template>
  <div class="flex items-center gap-1.5">
    <dl
      :class="[
        'grid grid-cols-[auto_auto] items-center whitespace-nowrap tabular-nums',
        size === 'lg' ? 'gap-x-2.5 gap-y-1' : 'gap-x-2 gap-y-1 text-xs'
      ]"
    >
      <dt
        :class="[
          'inline-flex items-center gap-1 text-gray-500 dark:text-gray-400',
          size === 'lg' ? 'text-sm' : ''
        ]"
      >
        <Icon
          name="arrowUp"
          size="sm"
          :class="[size === 'lg' ? 'h-4 w-4' : 'h-3.5 w-3.5', 'text-orange-500 dark:text-orange-400']"
          aria-hidden="true"
        />
        {{ t('traffic.upload') }}
      </dt>
      <dd
        :class="[
          'text-gray-900 dark:text-white',
          size === 'lg' ? 'text-base font-bold' : 'font-medium'
        ]"
      >
        {{ formatTrafficBytes(row.client_received_bytes) }}
      </dd>
      <dt
        :class="[
          'inline-flex items-center gap-1 text-gray-500 dark:text-gray-400',
          size === 'lg' ? 'text-sm' : ''
        ]"
      >
        <Icon
          name="arrowDown"
          size="sm"
          :class="[size === 'lg' ? 'h-4 w-4' : 'h-3.5 w-3.5', 'text-blue-500 dark:text-blue-400']"
          aria-hidden="true"
        />
        {{ t('traffic.download') }}
      </dt>
      <dd
        :class="[
          'text-gray-900 dark:text-white',
          size === 'lg' ? 'text-base font-bold' : 'font-medium'
        ]"
      >
        {{ formatTrafficBytes(row.client_sent_bytes) }}
      </dd>
    </dl>
    <HelpTooltip width-class="w-72">
      <div class="space-y-2 whitespace-normal">
        <div class="font-medium">{{ t('traffic.upstreamShort') }}</div>
        <dl class="grid grid-cols-[auto_auto] items-center gap-x-3 gap-y-1 whitespace-nowrap tabular-nums">
          <dt class="inline-flex items-center gap-1 text-gray-300">
            <Icon name="arrowUp" size="sm" class="h-3.5 w-3.5 text-orange-400" aria-hidden="true" />
            {{ t('traffic.upstreamSent') }}
          </dt>
          <dd class="text-right font-medium">{{ formatTrafficBytes(row.upstream_sent_bytes) }}</dd>
          <dt class="inline-flex items-center gap-1 text-gray-300">
            <Icon name="arrowDown" size="sm" class="h-3.5 w-3.5 text-blue-400" aria-hidden="true" />
            {{ t('traffic.upstreamReceived') }}
          </dt>
          <dd class="text-right font-medium">{{ formatTrafficBytes(row.upstream_received_bytes) }}</dd>
        </dl>
        <p class="text-gray-300">{{ hint || t('traffic.requestHint') }}</p>
      </div>
    </HelpTooltip>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatTrafficBytes } from '@/utils/traffic'
import type { UsageLog } from '@/types'

defineProps<{
  hint?: string
  size?: 'sm' | 'lg'
  row: Pick<UsageLog, 'client_received_bytes' | 'client_sent_bytes' | 'upstream_received_bytes' | 'upstream_sent_bytes'>
}>()
const { t } = useI18n()
</script>
