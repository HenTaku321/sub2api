<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600">
    <p v-if="platform === 'google'" class="input-hint">{{ t('admin.accounts.translation.google') }}</p>
    <div v-else class="grid gap-4 sm:grid-cols-2">
      <div>
        <label class="input-label" for="deepl-plan">{{ t('admin.accounts.translation.plan') }}</label>
        <Select id="deepl-plan" v-model="form.plan" :options="planOptions" />
      </div>
      <label class="flex-1">
        <span class="input-label">DeepL API Key</span>
        <input v-model="form.key" class="input" type="password" autocomplete="new-password"
          :required="!editing" :placeholder="editing ? t('admin.accounts.translation.keepKey') : ''" />
      </label>
    </div>
    <p v-if="platform === 'deepl' && form.plan === 'free'" class="input-hint">{{ t('admin.accounts.translation.freeHint') }}</p>
    <label class="block">
      <span class="input-label">{{ t('admin.accounts.translation.maxChars') }}</span>
      <input v-model.number="form.maxChars" class="input" type="number" required min="1" :max="TRANSLATION_MAX_CHARS"
        step="1" data-testid="translation-max-chars" />
      <span class="input-hint">{{ t('admin.accounts.translation.maxCharsHint', { max: TRANSLATION_MAX_CHARS }) }}</span>
    </label>
    <div v-for="(row, i) in form.targets" :key="i" class="flex items-end gap-2">
      <label class="min-w-0 flex-1">
        <span class="input-label">{{ t('admin.accounts.translation.model') }}</span>
        <input v-model="row.model" class="input" required maxlength="100" :placeholder="platform + '-en'" />
      </label>
      <label class="min-w-0 flex-1">
        <span class="input-label">{{ t('admin.accounts.translation.language') }}</span>
        <input v-model="row.lang" class="input" required :placeholder="platform === 'deepl' ? 'EN-US' : 'en'" />
      </label>
      <button type="button" class="btn btn-secondary" :disabled="form.targets.length === 1"
        :aria-label="t('admin.accounts.translation.remove')" @click="form.targets.splice(i, 1)">×</button>
    </div>
    <button type="button" class="btn btn-secondary" :disabled="form.targets.length >= 100"
      @click="form.targets.push({ model: '', lang: '' })">+ {{ t('admin.accounts.translation.add') }}</button>
    <p class="input-hint">{{ t('admin.accounts.translation.hint') }}</p>
    <p class="input-hint">{{ t('admin.accounts.translation.price', { price: getPlatformSpec(platform)?.translation_price_per_million }) }}</p>
  </section>
</template>

<script setup lang="ts">
import Select from '@/components/common/Select.vue'
import { useI18n } from 'vue-i18n'
import { getPlatformSpec } from '@/constants/platformCatalog'
import { TRANSLATION_MAX_CHARS, type TranslationForm } from './translationAccount'

defineProps<{ platform: string; editing?: boolean }>()
const planOptions = [
  { value: 'free', label: 'DeepL API Free' },
  { value: 'pro', label: 'DeepL API Pro' }
]
const form = defineModel<TranslationForm>({ required: true })
const { t } = useI18n()
</script>
