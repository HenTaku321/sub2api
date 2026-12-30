<template>
  <iframe
    class="pointer-events-none block h-full w-full border-0 bg-white"
    :title="title || t('admin.modelEffects.scene')"
    tabindex="-1"
    sandbox="allow-same-origin"
    referrerpolicy="no-referrer"
    :srcdoc="previewShell"
    @load="render"
  />
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { mountEffectScene, observeBurger, previewShell, type EffectChecks } from '@/utils/modelEffectPreview'

const { t } = useI18n()
const props = defineProps<{ html: string; probeId?: string; title?: string }>()
const emit = defineEmits<{ checked: [checks: EffectChecks]; failed: [reason: 'blocked' | 'tooComplex'] }>()
let timeout: ReturnType<typeof setTimeout>
let stop: (() => void) | undefined
let closed = false

onMounted(() => {
  timeout = setTimeout(() => emit('failed', 'blocked'), 5000)
})

function render(event: Event) {
  if (closed || stop) return
  try {
    const doc = (event.target as HTMLIFrameElement).contentDocument
    if (!doc || doc.URL !== 'about:srcdoc') return
    clearTimeout(timeout)
    const problem = mountEffectScene(doc, props.html)
    if (problem) return emit('failed', problem)
    if (props.probeId) stop = observeBurger(doc, props.probeId, checks => emit('checked', checks))
  } catch {
    emit('failed', 'blocked')
  }
}

onBeforeUnmount(() => {
  closed = true
  clearTimeout(timeout)
  stop?.()
})
</script>
