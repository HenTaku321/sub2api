<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.customDuplicateAccount')"
    :close-on-escape="!submitting"
    :show-close-button="!submitting"
    @close="close"
  >
    <form id="custom-duplicate-account" class="space-y-4" @submit.prevent="submit">
      <p class="text-sm text-gray-600 dark:text-gray-400">
        {{ t('admin.accounts.duplicateConfigHint', { name: account?.name }) }}
      </p>
      <label class="block">
        <span class="input-label">{{ t('admin.accounts.duplicateName') }}</span>
        <input v-model="name" class="input" maxlength="100" required :disabled="submitting" />
      </label>
      <label class="block">
        <span class="input-label">{{ t('admin.accounts.duplicateTargetPlatform') }}</span>
        <select v-model="platform" class="input" required :disabled="submitting">
          <option v-for="option in platformOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>
      </label>
      <p v-if="crossPlatform" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
        {{ t('admin.accounts.duplicateCrossPlatformHint') }}
      </p>
    </form>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="close">
          {{ t('common.cancel') }}
        </button>
        <button type="submit" form="custom-duplicate-account" class="btn btn-primary" :disabled="submitting || !name.trim() || !platform">
          {{ submitting ? t('common.processing') : t('admin.accounts.duplicateSubmit') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { isTranslationPlatform } from '@/components/account/translationAccount'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import { buildModelMappingObject, getModelsByPlatform } from '@/composables/useModelWhitelist'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import type { Account } from '@/types'

const props = defineProps<{ show: boolean; account: Account | null }>()
const emit = defineEmits<{ close: []; duplicated: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const name = ref('')
const platform = ref('')
const submitting = ref(false)
const platformOptions = computed(() => CONCRETE_PLATFORM_OPTIONS.filter(option => option.value !== 'antigravity' && !isTranslationPlatform(option.value)))
const crossPlatform = computed(() => platform.value !== props.account?.platform)

watch(() => [props.show, props.account] as const, () => {
  if (!props.show || !props.account) return
  name.value = `${Array.from(props.account.name.trim()).slice(0, 93).join('')} (Copy)`
  platform.value = props.account.platform
}, { immediate: true })

function close() {
  if (!submitting.value) emit('close')
}

async function submit() {
  if (submitting.value || !props.account || !name.value.trim() || !platform.value) return
  submitting.value = true
  try {
    const modelMapping = buildModelMappingObject('whitelist', getModelsByPlatform(platform.value), []) ?? {}
    const account = await adminAPI.accounts.duplicate(props.account.id, {
      platform: platform.value,
      name: name.value,
      model_mapping: modelMapping
    })
    appStore.showSuccess(t('admin.accounts.duplicateSuccess', { name: account.name }))
    emit('duplicated')
    emit('close')
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.duplicateFailed')))
  } finally {
    submitting.value = false
  }
}
</script>
