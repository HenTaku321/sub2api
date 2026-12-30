<template>
  <section class="card overflow-hidden text-sm text-gray-700 dark:text-gray-200">
    <header class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t(ns + 'title') }}</h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(ns + 'description') }}</p>
    </header>

    <div v-if="loading" class="p-6 text-gray-500">{{ t('common.loading') }}</div>
    <div v-else-if="form" class="space-y-5 p-6" @input="resetFeedback">
      <fieldset :disabled="!!pending" class="space-y-5">
        <div>
          <label class="flex items-center gap-2 font-medium">
            <input v-model="form.enabled" name="enabled" type="checkbox" :disabled="clearToken" />
            {{ t(ns + 'enable') }}
          </label>
          <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'scope') }}</p>
        </div>

        <div class="grid gap-4 md:grid-cols-2">
          <div>
            <label class="block font-medium">Bot Token</label>
            <input v-model.trim="token" name="bot_token" type="password" autocomplete="new-password" spellcheck="false"
                   class="input mt-1 w-full" maxlength="150" :required="form.enabled && !hasToken" :disabled="clearToken"
                   :placeholder="t(ns + (hasToken ? 'keepToken' : 'tokenHint'))" />
            <label v-if="hasToken" class="mt-2 flex items-center gap-2 text-xs text-rose-700 dark:text-rose-300">
              <input v-model="clearToken" name="clear_bot_token" type="checkbox" @change="onClearToken" />
              {{ t(ns + 'clearToken') }}
            </label>
            <p v-if="!hasKey" class="mt-2 text-xs text-amber-700 dark:text-amber-300">{{ t(ns + 'errors.SECRET_ENCRYPTION_KEY_NOT_CONFIGURED') }}</p>
          </div>
          <div>
            <label class="block font-medium">Chat ID</label>
            <input v-model.trim="form.chat_id" name="chat_id" class="input mt-1 w-full" maxlength="33" autocomplete="off"
                   :required="form.enabled" placeholder="-1001234567890" />
            <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'chatHint', { example: '@channel' }) }}</p>
          </div>
        </div>

        <div class="space-y-4 rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
          <fieldset v-for="group in eventGroups" :key="group.title">
            <legend class="mb-2 font-medium">{{ t(ns + group.title) }}</legend>
            <div class="flex flex-wrap gap-x-4 gap-y-2">
              <label v-for="key in group.keys" :key="key" class="flex items-center gap-2">
                <input v-model="form.events[key]" :name="key" type="checkbox" />{{ t(ns + key) }}
              </label>
            </div>
          </fieldset>
          <label class="flex items-center gap-2 text-xs">
            <input v-model="form.include_manual" name="include_manual" type="checkbox" />{{ t(ns + 'includeManual') }}
          </label>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'changeHint') }}</p>
        </div>
        <p v-if="noEvents" class="text-amber-700 dark:text-amber-300">{{ t(ns + 'errors.TELEGRAM_EVENTS_REQUIRED') }}</p>
      </fieldset>

      <p v-if="error" role="alert" class="text-rose-600 dark:text-rose-400">{{ error }}</p>
      <p v-else-if="tested" role="status" class="text-emerald-700 dark:text-emerald-300">{{ t(ns + 'sent') }}</p>
      <div class="flex flex-wrap justify-end gap-2 border-t border-gray-100 pt-4 dark:border-dark-700">
        <button type="button" class="btn btn-secondary mr-auto" :disabled="!canTest || !!pending" @click="submit('test')">
          {{ t(ns + (pending === 'test' ? 'sending' : 'test')) }}
        </button>
        <button type="button" class="btn btn-primary" :disabled="!!pending || noEvents || (!hasKey && !!token)" @click="submit('save')">
          {{ t(pending === 'save' ? 'common.saving' : 'common.save') }}
        </button>
      </div>
    </div>
    <p v-else role="alert" class="p-6 text-rose-600 dark:text-rose-400">{{ error }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { telegramNotificationsAPI, type TelegramNotificationOptions } from '@/api/admin/notifications'
import { useAppStore } from '@/stores/app'
import { extractI18nErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const app = useAppStore()
const ns = 'admin.settings.notifications.telegram.'
const eventGroups = [
  { title: 'results', keys: ['success', 'failure', 'incomplete'] },
  { title: 'changes', keys: ['model_changed', 'family_changed', 'bank_changed'] },
  { title: 'effects', keys: ['effect_success', 'effect_failure'] },
] as const
const form = ref<TelegramNotificationOptions>()
const token = ref('')
const hasToken = ref(false)
const hasKey = ref(false)
const clearToken = ref(false)
const loading = ref(true)
const pending = ref<'save' | 'test'>()
const tested = ref(false)
const error = ref('')
const noEvents = computed(() => form.value?.enabled && !Object.values(form.value.events).some(Boolean))
const canTest = computed(() => !!form.value?.chat_id && !clearToken.value && (hasToken.value || !!token.value))

onMounted(async () => {
  try {
    const settings = await telegramNotificationsAPI.get()
    if (!settings?.events) {
      error.value = t(ns + 'errors.TELEGRAM_NOTIFICATION_SETTINGS_ERROR')
      return
    }
    hasToken.value = settings.bot_token_configured
    hasKey.value = settings.encryption_key_configured
    const { enabled, include_manual, chat_id, events } = settings
    form.value = { enabled, include_manual, chat_id, events }
  } catch (e) {
    error.value = extractI18nErrorMessage(e, t, ns + 'errors', t('common.error'))
  } finally {
    loading.value = false
  }
})
onBeforeUnmount(() => { token.value = '' })

function resetFeedback() {
  tested.value = false
  error.value = ''
}

function onClearToken() {
  if (!clearToken.value || !form.value) return
  form.value.enabled = false
  token.value = ''
}

async function submit(action: 'save' | 'test') {
  if (!form.value || pending.value) return
  resetFeedback()
  pending.value = action
  const credentials = token.value ? { bot_token: token.value } : {}
  try {
    if (action === 'test') {
      await telegramNotificationsAPI.test({ chat_id: form.value.chat_id, ...credentials })
      tested.value = true
    } else {
      const tokenWasProvided = !!token.value
      await telegramNotificationsAPI.save({ ...form.value, ...credentials, clear_bot_token: clearToken.value })
      token.value = ''
      hasToken.value = !clearToken.value && (hasToken.value || tokenWasProvided)
      clearToken.value = false
      app.showSuccess(t(ns + 'saved'))
    }
  } catch (e) {
    error.value = extractI18nErrorMessage(e, t, ns + 'errors', t('common.error'))
  } finally {
    pending.value = undefined
  }
}
</script>
