<template>
  <div>
    <div class="space-y-5 text-sm text-gray-800 dark:text-gray-100">
      <section class="card space-y-3 p-4 sm:p-5">
        <div class="grid items-end gap-3 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
          <div class="min-w-0">
            <label class="mb-1.5 block font-medium" for="effect-account">{{ t(ns + 'account') }}</label>
            <button id="effect-account" class="input flex w-full items-center gap-2 text-left" @click="picking = true">
              <span v-if="account" class="flex-1 truncate">{{ account.name }} · #{{ account.id }}</span>
              <span v-else class="flex-1 text-gray-500 dark:text-gray-400">{{ t(ns + 'pickAccount') }}</span>
              <Icon name="chevronDown" size="sm" />
            </button>
          </div>
          <div class="min-w-0">
            <label class="mb-1.5 block font-medium" for="effect-model">{{ t(ns + 'model') }}</label>
            <Select
              id="effect-model" v-model="model" :aria-label="t(ns + 'model')" :options="models" searchable
              :creatable="hasWildcard" :creatable-prefix="t(ns + 'useModel')"
              :disabled="!account || loadingModels || (!hasWildcard && !models.length)"
              :placeholder="loadingModels ? t('common.loading') : t(ns + (hasWildcard ? 'typeModel' : 'pickModel'))"
            />
          </div>
          <button v-if="generating" class="btn btn-secondary" @click="cancel">
            <Icon name="x" size="sm" />{{ t('common.cancel') }}
          </button>
          <button v-else class="btn btn-primary" :disabled="!account || !isEffectTextModel(model)" @click="generate">
            <Icon :name="result ? 'refresh' : 'play'" size="sm" />
            {{ t(ns + (result ? 'regenerate' : 'generate')) }}
          </button>
        </div>
        <p v-if="loadError" role="alert" class="text-rose-600 dark:text-rose-400">
          {{ loadError }}
          <button v-if="account" class="ml-2 underline" @click="loadModels(account)">{{ t('common.refresh') }}</button>
        </p>
        <details>
          <summary class="cursor-pointer">{{ t(ns + 'task') }} · {{ custom ? t(ns + 'custom') : t(ns + 'scene') }}</summary>
          <fieldset class="mt-2 space-y-2" :disabled="generating">
            <label class="block text-xs text-gray-500 dark:text-gray-400">
              {{ t(ns + 'promptHint') }}
              <textarea v-model.trim="prompt" name="effect_prompt" rows="3" maxlength="4000" class="input mt-1 w-full" :placeholder="t(ns + 'scene')" />
            </label>
            <label v-if="account?.platform === 'openai'" class="flex items-center gap-2">
              <input v-model="codex" type="checkbox" name="use_codex" />{{ t('admin.accounts.openai.useCodex') }}
            </label>
            <label class="flex items-center gap-2"><input v-model="warmup" type="checkbox" name="fingerprint_warmup" />{{ t(ns + 'warmup') }}</label>
          </fieldset>
        </details>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ warmup ? t(ns + 'planCost', { count: 2 }) : t(ns + 'cost') }}</p>
        <p v-if="useCodex" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accounts.dubias.contextCost') }}</p>
      </section>

      <div class="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_19rem]">
        <section class="card min-w-0 overflow-hidden" aria-labelledby="effect-scene">
          <header class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-5">
            <div class="flex items-center gap-3">
              <svg v-if="!custom" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"
                   class="h-10 w-10 rounded-xl bg-amber-100 text-amber-800 dark:bg-amber-400/15 dark:text-amber-300" aria-hidden="true">
                <path d="M12 18c0-11 20-11 20 0H12ZM12 26h20c0 6-20 6-20 0ZM11 22l5-1 5 2 6-2 6 1M6 16h2M5 21h2M7 26h1" />
              </svg>
              <div>
                <h2 id="effect-scene" class="text-base font-semibold">{{ t(ns + (custom ? 'custom' : 'scene')) }}</h2>
                <p class="text-xs text-gray-500 dark:text-gray-400">HTML / CSS</p>
              </div>
            </div>
            <div v-if="result" class="flex rounded-lg bg-gray-100 p-1 dark:bg-dark-700">
              <button v-for="tab in tabs" :key="tab" class="rounded-md px-3 py-1 text-xs font-medium"
                      :class="activeTab === tab ? 'bg-white shadow-sm dark:bg-dark-600' : 'text-gray-500 dark:text-gray-400'"
                      :aria-pressed="activeTab === tab" @click="setTab(tab)">
                {{ t(ns + tab) }}
              </button>
            </div>
          </header>
          <div class="stage h-[clamp(20rem,55vh,44rem)] border-y border-gray-100 dark:border-dark-700">
            <pre v-if="result && activeTab === 'source'" class="h-full overflow-auto bg-slate-950 p-4 text-xs leading-5 text-slate-100" tabindex="0"><code>{{ result.source }}</code></pre>
            <ModelEffectFrame
              v-else-if="result && html && !previewError" :key="playback" :html="html" :probe-id="custom ? undefined : result.probeId" :title="custom ? t(ns + 'custom') : undefined"
              @checked="checks = $event" @failed="previewError = $event"
            />
            <div v-else class="flex h-full items-center justify-center px-5 text-center" aria-live="polite">
              <div v-if="generationError || previewError" role="alert" class="max-w-md space-y-2 [overflow-wrap:anywhere]">
                <Icon name="exclamationCircle" class="mx-auto text-rose-500" size="xl" />
                <p class="font-semibold">{{ t(ns + (generationError ? 'generationFailed' : 'previewFailed')) }}</p>
                <p class="text-gray-600 dark:text-gray-300">{{ generationError || t(ns + previewError) }}</p>
                <button v-if="result" class="btn btn-secondary btn-sm" @click="setTab('source')">{{ t(ns + 'source') }}</button>
              </div>
              <div v-else class="max-w-sm space-y-2">
                <Icon :name="generating ? 'refresh' : 'sparkles'" size="xl" class="mx-auto text-primary-500" :class="{ 'animate-spin': generating }" />
                <p class="text-base font-medium">{{ t(ns + (generating ? 'generating' : cancelled ? 'cancelled' : 'idle')) }}</p>
                <p class="leading-6 text-gray-500 dark:text-gray-400">{{ custom && !generating ? prompt : t(ns + (generating ? 'waiting' : 'brief')) }}</p>
              </div>
            </div>
          </div>
          <footer class="flex min-h-14 flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs text-gray-500 dark:text-gray-400 sm:px-5">
            <span>{{ t(ns + (activeTab === 'source' ? 'raw' : 'isolation')) }}</span>
            <button v-if="result && activeTab === 'source'" class="btn btn-secondary btn-sm" @click="copyToClipboard(result.source)">
              <Icon name="copy" size="sm" />{{ t('common.copy') }}
            </button>
            <button v-else-if="html && previewError !== 'tooComplex'" class="btn btn-secondary btn-sm" @click="replay">
              <Icon name="refresh" size="sm" />{{ t(ns + 'replay') }}
            </button>
          </footer>
        </section>

        <aside class="card min-w-0 space-y-4 p-5" aria-labelledby="effect-checks">
          <h2 id="effect-checks" class="font-semibold">{{ t(ns + 'checks') }}</h2>
          <ul class="space-y-3" aria-live="polite">
            <li v-for="key in visibleChecks" :key="key" class="flex items-center gap-2" :data-check="key">
              <Icon v-if="inspection[key] === true" name="checkCircle" class="text-emerald-500" />
              <Icon v-else-if="inspection[key] === false" name="xCircle" class="text-amber-500" />
              <Icon v-else name="clock" class="text-gray-400" />
              <span>{{ t(ns + key) }}</span>
              <span class="ml-auto text-xs" :class="inspection[key] === false ? 'text-amber-700 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'">
                {{ inspection[key] == null ? '—' : t(ns + (inspection[key] ? 'detected' : 'missing')) }}
              </span>
            </li>
          </ul>
          <p v-if="measuring" role="status" class="text-xs text-primary-600 dark:text-primary-300">{{ t(ns + 'measuring') }}</p>
          <p v-if="checks && !checks.marker" class="rounded-lg bg-amber-500/10 p-3 text-xs leading-5 text-amber-800 dark:text-amber-300">{{ t(ns + 'mismatch') }}</p>
          <p v-if="result?.context" class="text-xs">{{ fingerprintContextLabel(result.context, t) }}</p>
          <dl v-if="result" class="space-y-3 border-t border-gray-100 pt-4 text-xs dark:border-dark-700">
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t(ns + 'upstream') }}</dt>
              <dd class="mt-1 font-mono [overflow-wrap:anywhere]">{{ result.model }}</dd>
            </div>
            <div class="flex flex-wrap justify-between gap-1">
              <dt class="text-gray-500 dark:text-gray-400">{{ t(ns + 'elapsed') }}</dt>
              <dd class="tabular-nums">{{ (result.elapsedMs / 1000).toFixed(2) }} s</dd>
            </div>
            <div class="flex flex-wrap justify-between gap-1">
              <dt class="text-gray-500 dark:text-gray-400">{{ t(ns + 'probeId') }}</dt>
              <dd class="font-mono">{{ result.probeId }}</dd>
            </div>
          </dl>
          <p class="border-t border-gray-100 pt-4 text-xs leading-5 text-gray-500 dark:border-dark-700 dark:text-gray-400">{{ t(ns + 'limitations') }}</p>
        </aside>
      </div>
    </div>
    <TextProbeAccountPicker v-if="picking" :selected-id="account?.id" @select="selectAccount" @close="picking = false" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { adminAPI } from '@/api/admin'
import { generateModelEffect, InvalidEffectResponse, type ModelEffectResult } from '@/api/admin/modelEffects'
import ModelEffectFrame from '@/components/admin/account/ModelEffectFrame.vue'
import TextProbeAccountPicker from '@/components/admin/account/TextProbeAccountPicker.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import type { AccountListItem } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import { extractEffectHTML, type EffectChecks } from '@/utils/modelEffectPreview'
import { fingerprintContextLabel } from '@/utils/dubias'
import { isEffectTextModel, supportsTextProbe } from '@/utils/textProbe'

const { t } = useI18n()
const ns = 'admin.modelEffects.'
const route = useRoute()
const router = useRouter()
const { copyToClipboard } = useClipboard()
const picking = ref(false)
const account = shallowRef<AccountListItem>()
const models = ref<{ label: string; value: string }[]>([])
const hasWildcard = ref(false)
const model = ref('')
const prompt = ref('')
const codex = ref(false)
const warmup = ref(false)
const custom = computed(() => !!prompt.value)
const useCodex = computed(() => account.value?.platform === 'openai' && codex.value)
const loadingModels = ref(false)
const loadError = ref('')
const generating = ref(false)
const cancelled = ref(false)
const generationError = ref('')
const result = shallowRef<ModelEffectResult>()
const tabs = ['preview', 'source'] as const
const activeTab = ref<typeof tabs[number]>('preview')
const playback = ref(0)
const previewError = ref('')
const checks = ref<EffectChecks>()
const checkKeys = ['document', 'marker', 'visible', 'animated', 'moved'] as const
const html = computed(() => result.value && extractEffectHTML(result.value.source))
const inspection = computed(() => ({ document: result.value ? !!html.value : undefined, ...checks.value }))
const visibleChecks = computed(() => custom.value ? checkKeys.slice(0, 1) : checkKeys)
const measuring = computed(() => !custom.value && html.value && activeTab.value === 'preview' && !previewError.value && !checks.value)
let request: AbortController | undefined

function reset() {
  request?.abort()
  request = undefined
  generating.value = cancelled.value = false
  result.value = checks.value = undefined
  generationError.value = previewError.value = ''
  activeTab.value = 'preview'
}

function cancel() {
  reset()
  cancelled.value = true
}

function replay() {
  checks.value = undefined
  previewError.value = ''
  playback.value++
}

function setTab(tab: typeof tabs[number]) {
  if (activeTab.value === tab) return
  activeTab.value = tab
  if (tab === 'preview' && html.value) replay()
}

async function generate() {
  if (!account.value || generating.value || !isEffectTextModel(model.value)) return
  reset()
  generating.value = true
  const current = new AbortController()
  request = current
  try {
    const reply = await generateModelEffect(account.value.id, model.value, current.signal, {
      effect_prompt: prompt.value, use_codex: useCodex.value, fingerprint_warmup: warmup.value
    })
    if (current.signal.aborted) return
    result.value = reply
    if (!html.value) previewError.value = 'incomplete'
  } catch (cause) {
    if (!current.signal.aborted) {
      generationError.value = cause instanceof InvalidEffectResponse
        ? t(ns + 'invalidResponse') : extractApiErrorMessage(cause, t('common.error'))
    }
  } finally {
    if (request === current) {
      request = undefined
      generating.value = false
    }
  }
}

async function loadModels(selected?: AccountListItem) {
  reset()
  account.value = selected
  model.value = loadError.value = ''
  models.value = []
  hasWildcard.value = false
  loadingModels.value = !!selected
  if (!selected) return
  try {
    const choices = await adminAPI.accounts.getAvailableModels(selected.id)
    if (account.value !== selected) return
    hasWildcard.value = choices.some(m => m.id.includes('*'))
    models.value = choices.filter(m => isEffectTextModel(m.id)).map(m => ({ label: m.id, value: m.id }))
    model.value = models.value[0]?.value ?? ''
    if (!model.value && !hasWildcard.value) loadError.value = t(ns + 'noModels')
  } catch (cause) {
    if (account.value === selected) loadError.value = extractApiErrorMessage(cause, t('common.error'))
  } finally {
    if (account.value === selected) loadingModels.value = false
  }
}

function selectAccount(selected: AccountListItem) {
  picking.value = false
  if (account.value?.id === selected.id) return
  void loadModels(selected)
  void router.replace({ query: { ...route.query, account: String(selected.id) } })
}

watch([model, prompt, warmup, useCodex], reset)
watch(() => route.query.account, async (id, _, onCleanup) => {
  if (account.value && String(account.value.id) === id) return
  void loadModels()
  if (typeof id !== 'string' || !/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id))) return
  let stale = false
  onCleanup(() => { stale = true })
  try {
    const selected = await adminAPI.accounts.getById(Number(id))
    if (stale || account.value) return
    if (!supportsTextProbe(selected)) loadError.value = t(ns + 'unsupported')
    else await loadModels(selected)
  } catch (cause) {
    if (!stale && !account.value) loadError.value = extractApiErrorMessage(cause, t('admin.accounts.failedToLoad'))
  }
}, { immediate: true })
onBeforeUnmount(() => {
  request?.abort()
  account.value = undefined
})
</script>

<style scoped>
.stage {
  background-color: rgb(148 163 184 / 5%);
  background-image: radial-gradient(rgb(148 163 184 / 22%) 1px, transparent 1px);
  background-size: 18px 18px;
}
</style>
