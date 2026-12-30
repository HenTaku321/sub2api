<template>
  <article class="min-w-0 space-y-2 rounded-xl border border-gray-200 p-3 text-sm dark:border-dark-600">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <div class="min-w-0 [overflow-wrap:anywhere]">
        <strong>{{ title }}</strong>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ new Date(run.started_at).toLocaleString() }} · {{ run.elapsed_ms }} ms
          <span v-if="run.effect"> · {{ t(ns + 'upstream') }}: {{ run.effect.model }}</span>
        </p>
      </div>
      <slot />
    </header>
    <details v-if="run.effect_prompt" class="text-xs">
      <summary class="cursor-pointer">{{ t(ns + 'task') }}</summary>
      <p class="mt-1 max-h-32 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere]">{{ run.effect_prompt }}</p>
    </details>
    <p v-else class="text-xs">{{ t(ns + 'scene') }}</p>
    <p v-if="run.codex_context" class="text-xs text-gray-500 dark:text-gray-400">{{ fingerprintContextLabel(run.codex_context, t) }}</p>
    <p v-if="run.error" role="alert" class="text-rose-600 [overflow-wrap:anywhere] dark:text-rose-400">{{ run.error }}</p>
    <template v-if="run.effect">
      <div class="flex flex-wrap gap-2">
        <button class="btn btn-secondary btn-sm" :disabled="!source || !html" @click="source = false">{{ t(ns + 'preview') }}</button>
        <button class="btn btn-secondary btn-sm" :disabled="source" @click="source = true">{{ t(ns + 'source') }}</button>
        <button v-if="source" class="btn btn-secondary btn-sm" @click="copyToClipboard(run.effect.source)">{{ t('common.copy') }}</button>
        <button v-else class="btn btn-secondary btn-sm" @click="replay">{{ t(ns + 'replay') }}</button>
      </div>
      <div class="h-[clamp(16rem,44vh,40rem)] overflow-hidden rounded-lg">
        <pre v-if="source" class="h-full overflow-auto bg-slate-950 p-3 text-xs text-slate-100" tabindex="0"><code>{{ run.effect.source }}</code></pre>
        <p v-else-if="error" role="alert">{{ t(ns + error) }}</p>
        <ModelEffectFrame v-else-if="html" :key="playback" :title="title" :html="html"
                          :probe-id="run.effect_prompt ? undefined : run.effect.probe_id"
                          @failed="error = $event" @checked="mismatch = !$event.marker" />
      </div>
      <p v-if="mismatch && !source" class="text-xs text-amber-700 dark:text-amber-300">{{ t(ns + 'mismatch') }}</p>
      <p class="text-xs text-gray-500 dark:text-gray-400">{{ t(ns + (source ? 'raw' : 'isolation')) }}</p>
    </template>
  </article>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DubiasRun } from '@/api/admin/dubias'
import { useClipboard } from '@/composables/useClipboard'
import { fingerprintContextLabel } from '@/utils/dubias'
import { extractEffectHTML } from '@/utils/modelEffectPreview'
import ModelEffectFrame from './ModelEffectFrame.vue'

const props = defineProps<{ title: string; run: DubiasRun }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const ns = 'admin.modelEffects.'
const html = computed(() => props.run.effect && extractEffectHTML(props.run.effect.source))
const source = ref(!html.value)
const playback = ref(0)
const error = ref('')
const mismatch = ref(false)
function replay() {
  error.value = ''
  mismatch.value = false
  playback.value++
}
</script>
