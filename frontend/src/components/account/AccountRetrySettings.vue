<template>
  <section class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-center gap-2">
      <label class="flex items-center gap-2">
        <input type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600" :checked="enabled" @change="update('enabled', ($event.target as HTMLInputElement).checked)" />
        <span class="input-label mb-0">{{ t('admin.accounts.accountRetry.title') }}</span>
      </label>
      <HelpTooltip :content="t('admin.accounts.accountRetry.codexTimeoutHint')" width-class="w-80">
        <template #trigger>
          <span
            class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full bg-gray-200 text-xs text-gray-500 hover:bg-gray-300 dark:bg-dark-600 dark:text-gray-400 dark:hover:bg-dark-500"
          >
            ?
          </span>
        </template>
      </HelpTooltip>
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.accountRetry.hint') }}</p>
    <template v-if="enabled">
      <label class="block">
        <span class="input-label">{{ t('admin.accounts.accountRetry.statusCodes') }}</span>
        <input class="input" :value="modelValue.statusCodes" :placeholder="DEFAULT_ACCOUNT_RETRY_CODES.join(', ')" @input="update('statusCodes', ($event.target as HTMLInputElement).value)" />
        <span class="mt-1 block text-xs text-gray-500">{{ t('admin.accounts.accountRetry.statusCodesHint') }}</span>
      </label>
      <label class="block">
        <span class="input-label">{{ t('admin.accounts.accountRetry.count') }}</span>
        <input type="number" class="input" min="0" :max="MAX_ACCOUNT_RETRY_COUNT" step="1" :value="modelValue.count" @input="update('count', Number(($event.target as HTMLInputElement).value))" />
        <span class="mt-1 block text-xs text-gray-500">{{ t('admin.accounts.accountRetry.countHint') }}</span>
      </label>
      <fieldset>
        <legend class="input-label">{{ t('admin.accounts.accountRetry.interval') }}</legend>
        <div class="grid grid-cols-3 gap-3">
          <label v-for="unit in units" :key="unit" class="block">
            <span class="mb-1 block text-xs text-gray-500">{{ t(`admin.accounts.accountRetry.${unit}`) }}</span>
            <input type="number" class="input" min="0" :max="unit === 'hours' ? 24 : 59" step="1" :value="parts[unit]" @input="updateInterval(unit, ($event.target as HTMLInputElement).value)" />
          </label>
        </div>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.accountRetry.intervalHint') }}</p>
      </fieldset>
      <p v-if="modelValue.intervalSeconds >= 300" class="text-xs text-amber-700 dark:text-amber-400">{{ t('admin.accounts.accountRetry.longWaitHint') }}</p>
      <p v-if="validationError" role="alert" class="text-xs text-red-600">{{ t(`admin.accounts.accountRetry.${validationError}`) }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import { accountRetryValidationError, DEFAULT_ACCOUNT_RETRY_CODES, MAX_ACCOUNT_RETRY_COUNT, splitRetryInterval, type AccountRetrySettings } from '@/utils/accountRetry'

const props = defineProps<{ modelValue: AccountRetrySettings; poolMode: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: AccountRetrySettings] }>()
const { t } = useI18n()
const enabled = computed(() => props.modelValue.enabled ?? props.poolMode)
const parts = reactive(splitRetryInterval(props.modelValue.intervalSeconds))
watch(() => props.modelValue.intervalSeconds, seconds => {
  if (Number.isFinite(seconds) && seconds !== parts.hours * 3600 + parts.minutes * 60 + parts.seconds) {
    Object.assign(parts, splitRetryInterval(seconds))
  }
})
const units = ['hours', 'minutes', 'seconds'] as const
const validationError = computed(() => accountRetryValidationError(props.modelValue, props.poolMode))
function update<K extends keyof AccountRetrySettings>(key: K, value: AccountRetrySettings[K]) {
  emit('update:modelValue', { ...props.modelValue, [key]: value })
}
function updateInterval(unit: typeof units[number], value: string) {
  const n = Number(value)
  parts[unit] = n
  const valid = units.every(key => Number.isInteger(parts[key]) && parts[key] >= 0 && parts[key] <= (key === 'hours' ? 24 : 59))
  update('intervalSeconds', valid ? parts.hours * 3600 + parts.minutes * 60 + parts.seconds : NaN)
}
</script>
