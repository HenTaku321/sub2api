<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { generateCodexSessionSeed } from './codexSessionMask'

defineProps<{ prefix: 'create' | 'edit' }>()
const enabled = defineModel<boolean>('enabled', { required: true })
const seed = defineModel<string>('seed', { required: true })
const { t } = useI18n()

function toggle(value: boolean) {
  if (value && !seed.value.trim()) seed.value = generateCodexSessionSeed()
  enabled.value = value
}
</script>

<template>
  <div class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-center justify-between gap-4">
      <div>
        <div class="input-label mb-0">{{ t('admin.accounts.openai.codexSessionMasking') }}</div>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.codexSessionMaskingDesc') }}
        </p>
      </div>
      <Toggle
        :model-value="enabled"
        :data-testid="prefix + '-openai-codex-session-masking-toggle'"
        :aria-label="t('admin.accounts.openai.codexSessionMasking')"
        @update:model-value="toggle"
      />
    </div>
    <div v-if="enabled">
      <label :for="prefix + '-codex-session-seed'" class="input-label">
        {{ t('admin.accounts.openai.codexSessionMaskSeed') }}
      </label>
      <div class="flex items-center gap-2">
        <input
          :id="prefix + '-codex-session-seed'"
          v-model="seed"
          type="text"
          required
          pattern=".*\S.*"
          maxlength="128"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          class="input min-w-0 flex-1 font-mono"
          :aria-describedby="prefix + '-codex-session-seed-hint'"
        />
        <button
          type="button"
          class="btn btn-secondary shrink-0"
          data-testid="rotate-codex-session-seed"
          @click="seed = generateCodexSessionSeed()"
        >
          {{ t('admin.accounts.openai.codexSessionMaskRotate') }}
        </button>
      </div>
      <p :id="prefix + '-codex-session-seed-hint'" class="input-hint">
        {{ t('admin.accounts.openai.codexSessionMaskSeedHint') }}
      </p>
    </div>
  </div>
</template>
