<template>
  <BaseDialog :show="true" :title="t(ns + (plan ? 'edit' : 'create'))" width="wide" @close="emit('close')">
    <form id="dubias-plan" class="space-y-4 text-sm text-gray-700 dark:text-gray-200" @submit.prevent="save">
      <div v-if="plan" class="font-medium">{{ plan.account_name }} · {{ plan.model_id }}</div>
      <template v-else>
        <p class="break-words font-medium">{{ t(ns + 'selected', { count: accounts.length }) }} · {{ accounts.map(a => a.name).join(', ') }}</p>
        <label class="block">{{ t(ns + 'model') }}
          <input v-model.trim="model" class="input mt-1 w-full" name="model_id" required maxlength="160" list="dubias-models" :placeholder="t(ns + 'modelHint')" />
          <datalist id="dubias-models"><option v-for="id in models" :key="id" :value="id" /></datalist>
        </label>
      </template>
      <label v-if="effects" class="block">
        {{ t(fx + 'task') }}
        <textarea v-model.trim="form.effect_prompt" name="effect_prompt" rows="3" maxlength="4000"
                  class="input mt-1 w-full" :placeholder="t(fx + 'scene')" />
        <span class="text-xs text-gray-500 dark:text-gray-400">{{ t(fx + 'promptHint') }}</span>
      </label>
      <div class="grid gap-3 sm:grid-cols-2">
        <label>{{ t(ns + 'schedule') }} · {{ timezone }}
          <select v-model="preset" class="input mt-1 w-full" @change="form.cron_expression = preset">
            <option v-for="(name, expr) in presets" :key="expr" :value="expr">{{ t(ns + name) }}</option>
            <option value="">{{ t(ns + 'custom') }}</option>
          </select>
        </label>
        <label>{{ t(ns + 'keep') }}
          <input v-model.number="form.max_results" class="input mt-1 w-full" type="number" required min="1" max="1000" />
        </label>
        <label v-if="!preset" class="col-span-full">Cron
          <input v-model.trim="form.cron_expression" required class="input mt-1 w-full font-mono" placeholder="0 0 * * *" maxlength="100" />
        </label>
      </div>
      <div class="space-y-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
        <label class="flex items-center gap-2"><input v-model="form.enabled" type="checkbox" />{{ t(ns + 'enable') }}</label>
        <label v-if="supportsCodex" class="flex items-center gap-2"><input v-model="form.use_codex" type="checkbox" />{{ t('admin.accounts.openai.useCodex') }}</label>
        <p v-if="supportsCodex && form.use_codex" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.useCodexHint') }}</p>
        <label class="flex items-center gap-2"><input v-model="form.fingerprint_warmup" name="fingerprint_warmup" type="checkbox" />{{ t(effects ? fx + 'warmup' : 'admin.accounts.openai.fingerprint.warmup') }}</label>
        <p v-if="!effects && form.fingerprint_warmup && showCodexContext" class="pl-5 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.fingerprint.warmupHint') }}</p>
        <label v-if="!effects" class="flex items-center gap-2"><input v-model="form.fingerprint_concurrent" type="checkbox" />{{ t('admin.accounts.openai.fingerprint.concurrent') }}</label>
      </div>
      <p class="text-xs text-amber-700 dark:text-amber-300">{{ t(effects ? fx + 'planCost' : ns + 'cost', { count: requestCount }) }}</p>
      <p v-if="showCodexContext" class="text-xs text-amber-700 dark:text-amber-300">{{ t(ns + 'contextCost') }}</p>
      <p v-if="error" role="alert" class="text-rose-600 dark:text-rose-400">{{ error }}</p>
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" form="dubias-plan" type="submit" :disabled="saving || !model">{{ t('common.save') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { dubiasAPI, type DubiasPlan } from '@/api/admin/dubias'
import type { AccountListItem } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import { dubiasOptions } from '@/utils/dubias'
import { isEffectTextModel } from '@/utils/textProbe'
import BaseDialog from '@/components/common/BaseDialog.vue'

const props = defineProps<{ effects?: boolean; accounts: AccountListItem[]; plan?: DubiasPlan; timezone?: string }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const ns = 'admin.accounts.dubias.'
const fx = 'admin.modelEffects.'
const { t } = useI18n()
const presets: Record<string, string> = { '0 * * * *': 'hourly', '0 */6 * * *': 'sixHours', '0 0 * * *': 'daily', '0 0 * * 1': 'weekly' }
const form = ref(dubiasOptions(props.plan))
const preset = ref(presets[form.value.cron_expression] ? form.value.cron_expression : '')
const model = ref(props.plan?.model_id ?? '')
const models = ref<string[]>([])
const supportsCodex = props.plan ? props.plan.platform === 'openai' : props.accounts.some(a => a.platform === 'openai')
if (props.effects) {
  form.value.effect_prompt = props.plan?.effect_prompt ?? ''
  form.value.fingerprint_concurrent = false
  if (!supportsCodex) form.value.use_codex = false
}
const requestCount = computed(() => (props.plan ? 1 : props.accounts.length) *
  ((props.effects ? 1 : 3) + Number(form.value.fingerprint_warmup)))
const showCodexContext = computed(() => form.value.use_codex && supportsCodex)
const error = ref('')
const saving = ref(false)

onMounted(async () => {
  if (props.plan || !props.accounts.length) return
  // Suggestions come from the first account. The server validates the entire batch atomically.
  const choices = await adminAPI.accounts.getAvailableModels(props.accounts[0].id).catch(() => [])
  models.value = choices.map(m => m.id).filter(id => props.effects ? isEffectTextModel(id) : !/^(gpt-image-|gemini-.*image)/i.test(id))
})
async function save() {
  if (saving.value || !model.value) return
  saving.value = true
  error.value = ''
  try {
    if (props.plan) await dubiasAPI.update(props.plan.id, form.value)
    else await dubiasAPI.create(props.accounts.map(a => a.id), model.value, form.value)
    emit('saved')
  } catch (e) {
    error.value = (e as { status?: number }).status === 409 ? t(ns + 'conflict') : extractApiErrorMessage(e, t('common.error'))
  } finally {
    saving.value = false
  }
}
</script>
