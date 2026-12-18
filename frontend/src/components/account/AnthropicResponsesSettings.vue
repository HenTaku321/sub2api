<template>
  <div class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600" data-testid="anthropic-responses-settings">
    <fieldset>
      <legend class="input-label mb-0">{{ t('admin.accounts.anthropic.removeTools') }}</legend>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.accounts.anthropic.removeToolsDesc') }}
      </p>
      <div class="mt-3 grid gap-2 sm:grid-cols-2">
        <label v-for="tool in hostedToolTypes" :key="tool" class="flex cursor-pointer items-center gap-2 text-sm">
          <input
            v-model="removeTools"
            type="checkbox"
            :value="tool"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
          />
          <span>
            {{ t('admin.accounts.anthropic.tools.' + tool) }}
            <code class="block text-xs text-gray-500 dark:text-gray-400">{{ tool }}</code>
          </span>
        </label>
      </div>
    </fieldset>
    <div class="flex items-center justify-between gap-4">
      <div>
        <span class="input-label mb-0">{{ t('admin.accounts.anthropic.preserveThinkingSignatures') }}</span>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.anthropic.preserveThinkingSignaturesDesc') }}
        </p>
      </div>
      <Toggle
        v-model="preserveThinkingSignatures"
        :aria-label="t('admin.accounts.anthropic.preserveThinkingSignatures')"
        data-testid="anthropic-responses-preserve-signatures"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { hostedToolTypes, type HostedToolType } from './anthropicResponses'

const { t } = useI18n()
const removeTools = defineModel<HostedToolType[]>('removeTools', { required: true })
const preserveThinkingSignatures = defineModel<boolean>('preserveThinkingSignatures', { required: true })
</script>
