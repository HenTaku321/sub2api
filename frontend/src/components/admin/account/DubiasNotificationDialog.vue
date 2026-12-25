<template>
  <BaseDialog :show="true" :title="t(ns + 'title')" :show-close-button="!pending" :close-on-escape="!pending" @close="emit('close')">
    <p v-if="loading" class="text-sm">{{ t('common.loading') }}</p>
    <form v-if="form" id="dubias-notifications" class="text-sm text-gray-700 dark:text-gray-200" @submit.prevent="submit('save')" @input="resetFeedback">
      <fieldset :disabled="!!pending" class="space-y-4">
        <div class="space-y-1">
          <label class="flex items-center gap-2 font-medium">
            <input v-model="form.enabled" name="enabled" type="checkbox" :disabled="clearToken" />{{ t(ns + 'enable') }}
          </label>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'scope') }}</p>
        </div>
        <div class="space-y-2">
          <label class="block">Bot Token
            <input v-model.trim="token" name="bot_token" type="password" autocomplete="new-password" spellcheck="false"
                   class="input mt-1 w-full" maxlength="150" :required="form.enabled && !hasToken" :disabled="clearToken"
                   :placeholder="t(ns + (hasToken ? 'keepToken' : 'tokenHint'))" />
          </label>
          <label v-if="hasToken" class="flex items-center gap-2 text-xs text-rose-700 dark:text-rose-300">
            <input v-model="clearToken" name="clear_bot_token" type="checkbox" @change="onClearToken" />{{ t(ns + 'clearToken') }}
          </label>
          <p v-if="!hasKey" class="text-xs text-amber-700 dark:text-amber-300">{{ t(ns + 'errors.SECRET_ENCRYPTION_KEY_NOT_CONFIGURED') }}</p>
          <label class="block">Chat ID
            <input v-model.trim="form.chat_id" name="chat_id" class="input mt-1 w-full" maxlength="33" autocomplete="off"
                   :required="form.enabled" placeholder="-1001234567890" />
          </label>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'chatHint', { example: '@channel' }) }}</p>
        </div>
        <div class="space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
          <fieldset v-for="group in eventGroups" :key="group.title">
            <legend class="mb-2 font-medium">{{ t(ns + group.title) }}</legend>
            <div class="flex flex-wrap gap-x-4 gap-y-2">
              <label v-for="key in group.keys" :key="key" class="flex items-center gap-2">
                <input v-model="form.events[key]" :name="key" type="checkbox" />{{ t(ns + key) }}
              </label>
            </div>
            <label v-if="group.title === 'results'" class="mt-2 flex items-center gap-2 text-xs">
              <input v-model="form.include_manual" name="include_manual" type="checkbox" />{{ t(ns + 'includeManual') }}
            </label>
          </fieldset>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(ns + 'changeHint') }}</p>
        </div>
        <p v-if="noEvents" class="text-amber-700 dark:text-amber-300">{{ t(ns + 'errors.DUBIAS_EVENTS_REQUIRED') }}</p>
      </fieldset>
    </form>
    <p v-if="error" role="alert" class="mt-3 text-sm text-rose-600 dark:text-rose-400">{{ error }}</p>
    <p v-else-if="tested" role="status" class="mt-3 text-sm text-emerald-700 dark:text-emerald-300">{{ t(ns + 'sent') }}</p>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary mr-auto" :disabled="!canTest || !!pending" @click="submit('test')">
          {{ t(ns + (pending === 'test' ? 'sending' : 'test')) }}
        </button>
        <button type="button" class="btn btn-secondary" :disabled="!!pending" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button type="submit" form="dubias-notifications" class="btn btn-primary" :disabled="!form || !!pending || noEvents || (!hasKey && !!token)">
          {{ t(pending === 'save' ? 'common.saving' : 'common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { dubiasAPI, type DubiasNotificationOptions } from '@/api/admin/dubias'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores/app'
import { extractI18nErrorMessage } from '@/utils/apiError'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const ns = 'admin.accounts.dubias.notifications.'
const eventGroups = [
  { title: 'results', keys: ['success', 'failure', 'incomplete'] },
  { title: 'changes', keys: ['model_changed', 'family_changed', 'bank_changed'] }
] as const
const form = ref<DubiasNotificationOptions>()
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
    const settings = await dubiasAPI.notifications()
    if (!settings?.events) {
      error.value = t(ns + 'errors.DUBIAS_NOTIFICATION_SETTINGS_ERROR')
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
      await dubiasAPI.testNotifications({ chat_id: form.value.chat_id, ...credentials })
      tested.value = true
    } else {
      await dubiasAPI.saveNotifications({ ...form.value, ...credentials, clear_bot_token: clearToken.value })
      token.value = ''
      app.showSuccess(t(ns + 'saved'))
      emit('close')
    }
  } catch (e) {
    error.value = extractI18nErrorMessage(e, t, ns + 'errors', t('common.error'))
  } finally {
    pending.value = undefined
  }
}
</script>
