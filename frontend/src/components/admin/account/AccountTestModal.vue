<template>
  <BaseDialog
    :show="show"
    :title="fingerprintOnly ? t('admin.accounts.openai.fingerprint.title') : t('admin.accounts.testAccountConnection')"
    :width="isFingerprint ? 'wide' : 'normal'"
    @close="handleClose"
  >
    <div class="space-y-4">
      <!-- Account Info Card -->
      <div
        v-if="account"
        class="flex items-center justify-between rounded-xl border border-gray-200 bg-gradient-to-r from-gray-50 to-gray-100 p-3 dark:border-dark-500 dark:from-dark-700 dark:to-dark-600"
      >
        <div class="flex items-center gap-3">
          <div
            class="flex h-10 w-10 items-center justify-center rounded-lg bg-gradient-to-br from-primary-500 to-primary-600"
          >
            <Icon name="play" size="md" class="text-white" :stroke-width="2" />
          </div>
          <div>
            <div class="font-semibold text-gray-900 dark:text-gray-100">{{ account.name }}</div>
            <div class="flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400">
              <span
                class="rounded bg-gray-200 px-1.5 py-0.5 text-[10px] font-medium uppercase dark:bg-dark-500"
              >
                {{ account.type }}
              </span>
              <span>{{ t('admin.accounts.account') }}</span>
            </div>
          </div>
        </div>
        <span
          :class="[
            'rounded-full px-2.5 py-1 text-xs font-semibold',
            account.status === 'active'
              ? 'bg-green-100 text-green-700 dark:bg-green-500/20 dark:text-green-400'
              : 'bg-gray-100 text-gray-600 dark:bg-gray-700 dark:text-gray-400'
          ]"
        >
          {{ account.status }}
        </span>
      </div>

      <!-- Grok: mode first, then optional model / mode params -->
      <div v-if="isGrokAccount" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.grok.testMode') }}
        </label>
        <Select
          v-model="grokTestMode"
          :options="grokTestModeOptions"
          :disabled="status === 'connecting'"
        />
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.grok.testModeHint') }}
        </p>
      </div>

      <div v-if="showModelSelect" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.selectTestModel') }}
        </label>
        <Select
          v-model="selectedModelId"
          :options="modelOptionsForMode"
          :disabled="loadingModels || status === 'connecting'"
          value-key="id"
          label-key="display_name"
          :placeholder="loadingModels ? t('common.loading') + '...' : t('admin.accounts.selectTestModel')"
        />
      </div>

      <div v-if="isOpenAIAccount || isDubiasAccount" class="space-y-1.5">
        <label v-if="!fingerprintOnly" class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.openai.testMode') }}
        </label>
        <Select
          v-if="!fingerprintOnly && (isOpenAIAccount || isDubiasAccount)"
          v-model="testMode"
          :options="testModeOptions"
          :disabled="status === 'connecting'"
        />
        <label
          v-if="supportsCodex"
          class="flex items-center justify-between gap-3 py-1 text-sm font-medium text-gray-700 dark:text-gray-200"
        >
          <span>
            {{ t('admin.accounts.openai.useCodex') }}
            <span class="mt-0.5 block text-xs font-normal text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.openai.useCodexHint') }}
            </span>
          </span>
          <Toggle
            v-model="useCodex"
            :aria-label="t('admin.accounts.openai.useCodex')"
            :disabled="status === 'connecting'"
            class="disabled:cursor-not-allowed disabled:opacity-60"
          />
        </label>
        <div v-if="isFingerprint" class="space-y-1.5 rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
          <p v-if="!loadingModels && !selectedModelId" class="text-sm text-amber-700 dark:text-amber-300">
            {{ t('admin.accounts.openai.fingerprint.noModels') }}
          </p>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
            <input v-model="fingerprintWarmup" name="fingerprint_warmup" type="checkbox" :disabled="status === 'connecting'" />
            {{ t('admin.accounts.openai.fingerprint.warmup') }}
          </label>
          <p v-if="fingerprintWarmup && supportsCodex && useCodex" class="pl-5 text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.accounts.openai.fingerprint.warmupHint') }}
          </p>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
            <input v-model="fingerprintConcurrent" name="fingerprint_concurrent" type="checkbox" :disabled="status === 'connecting'" />
            {{ t('admin.accounts.openai.fingerprint.concurrent') }}
          </label>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
            {{ t(fingerprintRunId ? 'admin.accounts.openai.fingerprint.retryCost' : 'admin.accounts.openai.fingerprint.cost', { count: fingerprintWarmup ? 4 : 3 }) }}
            <span v-if="supportsCodex && useCodex" class="block text-amber-700 dark:text-amber-300">{{ t('admin.accounts.dubias.contextCost') }}</span>
            {{ t('admin.accounts.openai.fingerprint.hint') }}
          </p>
        </div>
      </div>

      <div v-if="supportsPromptInput" class="space-y-1.5">
        <TextArea
          v-model="testPrompt"
          id="account-test-prompt"
          :label="promptInputLabel"
          :placeholder="promptInputPlaceholder"
          :hint="promptInputHint"
          :disabled="status === 'connecting'"
          rows="3"
        />
      </div>
      <p
        v-else-if="isGrokAccount && promptInputHint"
        class="text-xs text-gray-500 dark:text-gray-400"
      >
        {{ promptInputHint }}
      </p>

      <!-- Optional media uploads for real generation / transcription -->
      <div v-if="supportsImageUpload" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ imageUploadLabel }}
        </label>
        <div class="flex items-center gap-3">
          <button
            type="button"
            class="btn btn-secondary btn-sm shrink-0"
            :disabled="status === 'connecting'"
            @click="imageFileInput?.click()"
          >
            {{ t('admin.accounts.grok.chooseImageFile') }}
          </button>
          <span class="min-w-0 truncate text-xs text-gray-500 dark:text-gray-400">
            {{
              uploadImageName
                ? t('common.selectedFile', { name: uploadImageName })
                : t('common.noFileSelected')
            }}
          </span>
          <input
            ref="imageFileInput"
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif"
            class="hidden"
            :disabled="status === 'connecting'"
            @change="onImageFileChange"
          />
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ imageUploadHint }}</p>
        <div v-if="uploadImagePreview" class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-500">
          <img
            :src="uploadImagePreview"
            :alt="t('admin.accounts.grok.uploadPreviewAlt')"
            class="max-h-40 w-full object-contain bg-gray-50 dark:bg-dark-700"
          />
        </div>
      </div>

      <div v-if="supportsAudioUpload" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.grok.audioUploadLabel') }}
        </label>
        <div class="flex items-center gap-3">
          <button
            type="button"
            class="btn btn-secondary btn-sm shrink-0"
            :disabled="status === 'connecting'"
            @click="audioFileInput?.click()"
          >
            {{ t('admin.accounts.grok.chooseAudioFile') }}
          </button>
          <span class="min-w-0 truncate text-xs text-gray-500 dark:text-gray-400">
            {{
              uploadAudioName
                ? t('common.selectedFile', { name: uploadAudioName })
                : t('common.noFileSelected')
            }}
          </span>
          <input
            ref="audioFileInput"
            type="file"
            accept="audio/*,.wav,.mp3,.m4a,.ogg,.webm"
            class="hidden"
            :disabled="status === 'connecting'"
            @change="onAudioFileChange"
          />
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grok.audioUploadHint') }}</p>
      </div>

      <!-- Terminal Output -->
      <div class="group relative">
        <div
          ref="terminalRef"
          :class="isFingerprint ? 'max-h-[52vh] space-y-2 rounded-xl bg-gray-50 p-3 text-sm dark:bg-dark-900' : 'max-h-[320px] min-h-[120px] rounded-xl border border-gray-700 bg-gray-900 p-4 font-mono text-sm dark:border-gray-800 dark:bg-black'"
          class="overflow-y-auto"
        >
          <!-- Status Line -->
          <div v-if="status === 'idle'" class="flex items-center gap-2 text-gray-500">
            <Icon name="play" size="sm" :stroke-width="2" />
            <span>{{ t('admin.accounts.readyToTest') }}</span>
          </div>
          <div v-else-if="status === 'connecting'" class="sticky top-0 flex items-center gap-2"
            :class="isFingerprint ? 'bg-gray-50 text-blue-700 dark:bg-dark-900 dark:text-blue-300' : 'bg-gray-900 text-yellow-400 dark:bg-black'">
            <Icon name="refresh" size="sm" class="animate-spin" :stroke-width="2" />
            <span>{{ fingerprintProgress || t('admin.accounts.connectingToApi') }}</span>
          </div>

          <!-- Output Lines -->
          <template v-if="!isFingerprint">
            <div v-for="(line, index) in outputLines" :key="index" :class="line.class">{{ line.text }}</div>
          </template>

          <!-- Streaming Content -->
          <div v-if="streamingContent" class="text-green-400">
            {{ streamingContent }}<span class="animate-pulse">_</span>
          </div>

          <!-- Result Status -->
          <div
            v-if="status === 'success' && !isFingerprint"
            class="mt-3 flex items-center gap-2 border-t border-gray-700 pt-3 text-green-400"
          >
            <Icon name="check" size="sm" :stroke-width="2" />
            <span>{{ t('admin.accounts.testCompleted') }}</span>
          </div>
          <DubiasReport
            v-if="isFingerprint || status === 'error'"
            :codex-context="codexContext"
            :samples="samples" :ranking="ranking" :diagnostic="diagnostic" :error="errorMessage" :fingerprint="isFingerprint"
            :can-retry="!!fingerprintRunId" :retrying-sample="retryingSample"
            @retry="startTest"
          />
        </div>

        <!-- Copy Button -->
        <button
          v-if="outputLines.length > 0"
          @click="copyOutput"
          class="ml-auto mt-1 flex items-center gap-1 rounded-md px-2 py-1 text-xs text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700"
          :title="t('admin.accounts.copyOutput')"
        >
          <Icon name="link" size="sm" :stroke-width="2" />{{ t('admin.accounts.copyOutput') }}
        </button>
      </div>

      <div v-if="generatedImages.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.imagePreview') }}
        </div>
        <div class="flex flex-wrap justify-center gap-3">
          <div
            v-for="(image, index) in generatedImages"
            :key="`${image.url}-${index}`"
            class="group/img relative cursor-pointer overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm transition hover:border-primary-300 hover:shadow-md dark:border-dark-500 dark:bg-dark-700"
            @click="previewImageUrl = image.url"
          >
            <img
              :src="image.url"
              :alt="t('admin.accounts.imagePreviewAlt', { index: index + 1 })"
              class="max-h-[360px] w-full object-contain"
            />
            <div class="absolute inset-0 flex items-center justify-center bg-black/0 transition-colors group-hover/img:bg-black/20">
              <Icon name="eye" size="lg" class="text-white opacity-0 drop-shadow-lg transition-opacity group-hover/img:opacity-100" :stroke-width="2" />
            </div>
            <div class="border-t border-gray-100 px-3 py-1.5 text-xs text-gray-500 dark:border-dark-500 dark:text-gray-300">
              {{ image.mimeType || 'image/*' }}
            </div>
          </div>
        </div>
      </div>

      <div v-if="generatedAudios.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.audioPreview') }}
        </div>
        <div
          v-for="(audio, index) in generatedAudios"
          :key="`audio-${index}`"
          class="rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-500 dark:bg-dark-700"
        >
          <audio :src="audio.url" controls class="w-full" :type="audio.mimeType" />
          <div class="mt-1 text-xs text-gray-500 dark:text-gray-300">{{ audio.mimeType || 'audio/*' }}</div>
        </div>
      </div>

      <div v-if="generatedVideos.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.videoPreview') }}
        </div>
        <div
          v-for="(video, index) in generatedVideos"
          :key="`video-${index}`"
          class="overflow-hidden rounded-xl border border-gray-200 bg-black dark:border-dark-500"
        >
          <video :src="video.url" controls class="max-h-[360px] w-full" :type="video.mimeType" />
          <div class="border-t border-gray-100 bg-white px-3 py-1.5 text-xs text-gray-500 dark:border-dark-500 dark:bg-dark-700 dark:text-gray-300">
            {{ video.mimeType || 'video/*' }}
          </div>
        </div>
      </div>

      <!-- Image Lightbox -->
      <Teleport to="body">
        <Transition name="fade">
          <div
            v-if="previewImageUrl"
            class="fixed inset-0 z-[100] flex items-center justify-center bg-black/80 p-4"
            @click.self="previewImageUrl = ''"
          >
            <button
              class="absolute right-4 top-4 rounded-full bg-black/50 p-2 text-white transition-colors hover:bg-black/70"
              @click="previewImageUrl = ''"
            >
              <Icon name="x" size="lg" :stroke-width="2" />
            </button>
            <img
              :src="previewImageUrl"
              :alt="t('admin.accounts.imageLightboxAlt')"
              class="max-h-[90vh] max-w-[90vw] rounded-lg object-contain shadow-2xl"
            />
          </div>
        </Transition>
      </Teleport>

      <!-- Test Info -->
      <div class="flex items-center justify-between px-1 text-xs text-gray-500 dark:text-gray-400">
        <div class="flex items-center gap-3">
          <span class="flex items-center gap-1">
            <Icon name="grid" size="sm" :stroke-width="2" />
            {{ t('admin.accounts.testModel') }}
          </span>
        </div>
        <span class="flex items-center gap-1">
          <Icon name="chat" size="sm" :stroke-width="2" />
          {{ testModeSummary }}
        </span>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button
          @click="handleClose"
          class="rounded-lg bg-gray-100 px-4 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
        >
          {{ t('common.close') }}
        </button>
        <button
          @click="startTest()"
          :disabled="!canStartTest"
          :class="[
            'flex items-center gap-2 rounded-lg px-4 py-2 text-sm font-medium transition-all',
            !canStartTest
              ? 'cursor-not-allowed bg-primary-400 text-white'
              : status === 'success'
                ? 'bg-green-500 text-white hover:bg-green-600'
                : status === 'error'
                  ? 'bg-orange-500 text-white hover:bg-orange-600'
                  : 'bg-primary-500 text-white hover:bg-primary-600'
          ]"
        >
          <Icon
            v-if="status === 'connecting'"
            name="refresh"
            size="sm"
            class="animate-spin"
            :stroke-width="2"
          />
          <Icon v-else-if="status === 'idle'" name="play" size="sm" :stroke-width="2" />
          <Icon v-else name="refresh" size="sm" :stroke-width="2" />
          <span>
            {{
              status === 'connecting'
                ? t('admin.accounts.testing')
                : status === 'idle'
                  ? t('admin.accounts.startTest')
                  : isFingerprint ? t('admin.accounts.openai.fingerprint.retryAll') : t('admin.accounts.retry')
            }}
          </span>
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch, nextTick, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import TextArea from '@/components/common/TextArea.vue'
import Toggle from '@/components/common/Toggle.vue'
import { Icon } from '@/components/icons'
import { useClipboard } from '@/composables/useClipboard'
import { buildApiUrl } from '@/api/client'
import { ADMIN_UI_REQUEST_HEADER } from '@/api/adminUIRequest'
import { adminAPI } from '@/api/admin'
import DubiasReport from './DubiasReport.vue'
import type { DubiasContext, FingerprintSample, FingerprintResult, TestDiagnostic } from '@/api/admin/dubias'
import { fingerprintContextLabel, fingerprintRankingTitle, supportsDubias } from '@/utils/dubias'
import type { Account, ClaudeModel } from '@/types'

const { t } = useI18n()
const { copyToClipboard } = useClipboard()

interface OutputLine {
  text: string
  class: string
}

interface PreviewMedia {
  url: string
  mimeType?: string
}

const props = defineProps<{
  show: boolean
  account: Account | null
  fingerprintOnly?: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const terminalRef = ref<HTMLElement | null>(null)
const status = ref<'idle' | 'connecting' | 'success' | 'error'>('idle')
const outputLines = ref<OutputLine[]>([])
const streamingContent = ref('')
const errorMessage = ref('')
const availableModels = ref<ClaudeModel[]>([])
const selectedModelId = ref('')
const testPrompt = ref('')
const loadingModels = ref(false)
let abortController: AbortController | null = null
const generatedImages = ref<PreviewMedia[]>([])
const generatedAudios = ref<PreviewMedia[]>([])
const generatedVideos = ref<PreviewMedia[]>([])
const previewImageUrl = ref('')
const testMode = ref<'default' | 'compact' | 'fingerprint'>('default')
const samples = ref<FingerprintSample[]>([])
const codexContext = ref<DubiasContext>()
const ranking = ref<FingerprintResult>()
const diagnostic = ref<TestDiagnostic>()
const useCodex = ref(true)
const fingerprintWarmup = ref(true)
const fingerprintConcurrent = ref(true)
const fingerprintRunId = ref('')
const retryingSample = ref<number>()
const fingerprintProgress = ref('')
let fingerprintResultReceived = false
const grokTestMode = ref<'text' | 'image' | 'video' | 'search' | 'tts' | 'stt' | 'realtime'>('text')
const uploadImageDataURL = ref('')
const uploadImagePreview = ref('')
const uploadImageName = ref('')
const uploadAudioDataURL = ref('')
const uploadAudioName = ref('')
const imageFileInput = ref<HTMLInputElement | null>(null)
const audioFileInput = ref<HTMLInputElement | null>(null)
const isOpenAIAccount = computed(() => props.account?.platform === 'openai')
const isDubiasAccount = computed(() => !!props.account && supportsDubias(props.account))
const isFingerprint = computed(() => isDubiasAccount.value && testMode.value === 'fingerprint')
const isGrokAccount = computed(() => props.account?.platform === 'grok')
const openAITestModeOptions = computed(() => [
  { value: 'default', label: t('admin.accounts.openai.testModeDefault') },
  { value: 'compact', label: t('admin.accounts.openai.testModeCompact') },
  ...(!isOpenAIAccount.value || supportsOpenAIImageTest.value || !props.account || !supportsDubias(props.account) ? [] : [
    { value: 'fingerprint', label: t('admin.accounts.openai.fingerprint.title') }
  ])
])
const testModeOptions = computed(() => isOpenAIAccount.value
  ? openAITestModeOptions.value
  : [
      { value: 'default', label: t('admin.accounts.openai.testModeDefault') },
      { value: 'fingerprint', label: t('admin.accounts.openai.fingerprint.title') }
    ])
const grokTestModeOptions = computed(() => [
  { value: 'text', label: t('admin.accounts.grok.testModeText') },
  { value: 'image', label: t('admin.accounts.grok.testModeImage') },
  { value: 'video', label: t('admin.accounts.grok.testModeVideo') },
  { value: 'search', label: t('admin.accounts.grok.testModeSearch') },
  { value: 'tts', label: t('admin.accounts.grok.testModeTTS') },
  { value: 'stt', label: t('admin.accounts.grok.testModeSTT') },
  { value: 'realtime', label: t('admin.accounts.grok.testModeRealtime') }
])
const prioritizedGeminiModels = ['gemini-3.1-flash-image', 'gemini-2.5-flash-image', 'gemini-3.5-flash', 'gemini-2.5-flash', 'gemini-2.5-pro', 'gemini-3-flash-preview', 'gemini-3-pro-preview', 'gemini-2.0-flash']
const supportsGeminiImageTest = computed(() => {
  const modelID = selectedModelId.value.toLowerCase()
  if (!modelID.startsWith('gemini-') || !modelID.includes('-image')) return false

  return props.account?.platform === 'gemini' || props.account?.platform === 'antigravity'
})

const supportsOpenAIImageTest = computed(() => {
  const modelID = selectedModelId.value.toLowerCase()
  if (!modelID.startsWith('gpt-image-')) return false
  return props.account?.platform === 'openai'
})

const isGrokImageModel = (id: string) => {
  const modelID = id.toLowerCase()
  return (
    modelID === 'grok-imagine' ||
    modelID === 'grok-imagine-edit' ||
    modelID.startsWith('grok-imagine-image')
  )
}
const isGrokVideoModel = (id: string) => {
  const modelID = id.toLowerCase()
  return modelID.startsWith('grok-imagine-video') || modelID.startsWith('grok-video')
}
const isGrokTextModel = (id: string) => !isGrokImageModel(id) && !isGrokVideoModel(id)

const supportsGrokImageTest = computed(
  () => isGrokAccount.value && grokTestMode.value === 'image'
)
const supportsGrokVideoTest = computed(
  () => isGrokAccount.value && grokTestMode.value === 'video'
)

const supportsImageTest = computed(
  () => supportsGeminiImageTest.value || supportsOpenAIImageTest.value || supportsGrokImageTest.value
)

// Model select only when the mode needs a model.
const showModelSelect = computed(() => {
  if (!isGrokAccount.value) return true
  return grokTestMode.value === 'text' || grokTestMode.value === 'image' || grokTestMode.value === 'video'
})

const modelOptionsForMode = computed(() => {
  if (isFingerprint.value) {
    return availableModels.value.filter((model) => {
      const id = model.id.trim().toLowerCase()
      return !id.startsWith('gpt-image-') && !(id.startsWith('gemini-') && id.includes('image'))
    })
  }
  if (!isGrokAccount.value) return availableModels.value
  if (grokTestMode.value === 'image') {
    return availableModels.value.filter((m) => isGrokImageModel(m.id))
  }
  if (grokTestMode.value === 'video') {
    return availableModels.value.filter((m) => isGrokVideoModel(m.id))
  }
  if (grokTestMode.value === 'text') {
    return availableModels.value.filter((m) => isGrokTextModel(m.id))
  }
  return []
})

const supportsCodex = computed(() =>
  isOpenAIAccount.value && !!selectedModelId.value && !supportsOpenAIImageTest.value &&
  testMode.value !== 'compact' && props.account?.extra?.synthetic_ui_test !== true
)

const supportsPromptInput = computed(() => {
  if (!props.account || props.account.extra?.synthetic_ui_test === true) return false
  if (isGrokAccount.value) return grokTestMode.value !== 'stt' && grokTestMode.value !== 'realtime'
  return testMode.value === 'default'
})

const supportsImageUpload = computed(
  () => isGrokAccount.value && (grokTestMode.value === 'image' || grokTestMode.value === 'video')
)
const supportsAudioUpload = computed(() => isGrokAccount.value && grokTestMode.value === 'stt')
const imageUploadLabel = computed(() =>
  grokTestMode.value === 'video'
    ? t('admin.accounts.grok.videoFirstFrameLabel')
    : t('admin.accounts.grok.imageUploadLabel')
)

const imageUploadHint = computed(() =>
  grokTestMode.value === 'video'
    ? t('admin.accounts.grok.videoFirstFrameHint')
    : t('admin.accounts.grok.imageUploadHint')
)

const readFileAsDataURL = (file: File): Promise<string> =>
  new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result || ''))
    reader.onerror = () => reject(new Error(t('admin.accounts.grok.fileReadFailed')))
    reader.readAsDataURL(file)
  })

const onImageFileChange = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) {
    uploadImageDataURL.value = ''
    uploadImagePreview.value = ''
    uploadImageName.value = ''
    return
  }
  if (file.size > 6 * 1024 * 1024) {
    errorMessage.value = t('admin.accounts.grok.mediaTooLarge')
    status.value = 'error'
    input.value = ''
    return
  }
  try {
    const dataURL = await readFileAsDataURL(file)
    uploadImageDataURL.value = dataURL
    uploadImagePreview.value = dataURL
    uploadImageName.value = file.name
  } catch {
    uploadImageDataURL.value = ''
    uploadImagePreview.value = ''
    uploadImageName.value = ''
    errorMessage.value = t('admin.accounts.grok.fileReadFailed')
    status.value = 'error'
  }
}

const onAudioFileChange = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) {
    uploadAudioDataURL.value = ''
    uploadAudioName.value = ''
    return
  }
  if (file.size > 6 * 1024 * 1024) {
    errorMessage.value = t('admin.accounts.grok.mediaTooLarge')
    status.value = 'error'
    input.value = ''
    return
  }
  try {
    uploadAudioDataURL.value = await readFileAsDataURL(file)
    uploadAudioName.value = file.name
  } catch {
    uploadAudioDataURL.value = ''
    uploadAudioName.value = ''
    errorMessage.value = t('admin.accounts.grok.fileReadFailed')
    status.value = 'error'
  }
}

const clearMediaUploads = () => {
  uploadImageDataURL.value = ''
  uploadImagePreview.value = ''
  uploadImageName.value = ''
  uploadAudioDataURL.value = ''
  uploadAudioName.value = ''
  if (imageFileInput.value) imageFileInput.value.value = ''
  if (audioFileInput.value) audioFileInput.value.value = ''
}

const promptInputLabel = computed(() => {
  if (supportsGrokVideoTest.value || grokTestMode.value === 'video') {
    return t('admin.accounts.videoPromptLabel')
  }
  if (supportsImageTest.value || grokTestMode.value === 'image') {
    return t('admin.accounts.imagePromptLabel')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchQueryLabel')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTextLabel')
  }
  return t('admin.accounts.textPromptLabel')
})

const promptInputPlaceholder = computed(() => {
  if (grokTestMode.value === 'video') {
    return t('admin.accounts.videoPromptPlaceholder')
  }
  if (grokTestMode.value === 'image' || supportsImageTest.value) {
    return t('admin.accounts.imagePromptPlaceholder')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchQueryPlaceholder')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTextPlaceholder')
  }
  return t('admin.accounts.textPromptPlaceholder', {
    message: props.account?.platform === 'typesafe' ? 'Sub2API connection test' : 'hi'
  })
})

const promptInputHint = computed(() => {
  if (grokTestMode.value === 'video') {
    return t('admin.accounts.videoTestHint')
  }
  if (grokTestMode.value === 'image' || supportsImageTest.value) {
    return t('admin.accounts.imageTestHint')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchTestHint')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTestHint')
  }
  if (grokTestMode.value === 'stt') {
    return t('admin.accounts.grok.sttTestHint')
  }
  if (grokTestMode.value === 'realtime') {
    return t('admin.accounts.grok.realtimeTestHint')
  }
  return ''
})

const testModeSummary = computed(() => {
  if (isFingerprint.value) return t('admin.accounts.openai.fingerprint.title')
  if (testMode.value === 'compact') return t('admin.accounts.openai.testModeCompact')
  if (isGrokAccount.value) {
    switch (grokTestMode.value) {
      case 'video':
        return t('admin.accounts.videoTestMode')
      case 'image':
        return t('admin.accounts.imageTestMode')
      case 'search':
        return t('admin.accounts.grok.searchTestMode')
      case 'tts':
        return t('admin.accounts.grok.ttsTestMode')
      case 'stt':
        return t('admin.accounts.grok.sttTestMode')
      case 'realtime':
        return t('admin.accounts.grok.realtimeTestMode')
      default:
        return t('admin.accounts.grok.textTestMode')
    }
  }
  if (supportsImageTest.value) return t('admin.accounts.imageTestMode')
  return t('admin.accounts.testPrompt')
})

const canStartTest = computed(() => {
  if (status.value === 'connecting') return false
  if (props.fingerprintOnly && !isFingerprint.value) return false
  if (isFingerprint.value && supportsOpenAIImageTest.value) return false
  if (isGrokAccount.value) {
    if (
      grokTestMode.value === 'search' ||
      grokTestMode.value === 'tts' ||
      grokTestMode.value === 'stt' ||
      grokTestMode.value === 'realtime'
    ) {
      return true // standalone modes (prompt/model optional)
    }
    return Boolean(selectedModelId.value)
  }
  return Boolean(selectedModelId.value)
})

const sortTestModels = (models: ClaudeModel[]) => {
  const priorityMap = new Map(prioritizedGeminiModels.map((id, index) => [id, index]))

  return [...models].sort((a, b) => {
    const aPriority = priorityMap.get(a.id) ?? Number.MAX_SAFE_INTEGER
    const bPriority = priorityMap.get(b.id) ?? Number.MAX_SAFE_INTEGER
    if (aPriority !== bPriority) return aPriority - bPriority
    return 0
  })
}

// Load available models when modal opens
const applyDefaultPromptForMode = () => {
  if (!supportsPromptInput.value) return
  if (testPrompt.value.trim()) return
  if (grokTestMode.value === 'video') {
    testPrompt.value = t('admin.accounts.videoPromptDefault')
  } else if (grokTestMode.value === 'image' || supportsImageTest.value) {
    testPrompt.value = t('admin.accounts.imagePromptDefault')
  } else if (grokTestMode.value === 'search') {
    testPrompt.value = t('admin.accounts.grok.searchQueryDefault')
  } else if (grokTestMode.value === 'tts') {
    testPrompt.value = t('admin.accounts.grok.ttsTextDefault')
  }
}

const pickDefaultModelForMode = () => {
  const opts = modelOptionsForMode.value
  if (!opts.length) {
    selectedModelId.value = ''
    return
  }
  if (opts.some((m) => m.id === selectedModelId.value)) return
  if (grokTestMode.value === 'text') {
    const preferred =
      opts.find((m) => m.id.includes('grok-4.5')) ||
      opts.find((m) => m.id === 'grok') ||
      opts[0]
    selectedModelId.value = preferred.id
    return
  }
  selectedModelId.value = opts[0].id
}

watch(
  [() => props.show, () => props.account?.id, () => props.fingerprintOnly],
  async ([newVal], _, onCleanup) => {
    let stale = false
    onCleanup(() => { stale = true })
    abortStream()
    if (newVal && props.account) {
      testPrompt.value = ''
      testMode.value = props.fingerprintOnly ? 'fingerprint' : 'default'
      useCodex.value = true
      fingerprintWarmup.value = true
      fingerprintConcurrent.value = true
      grokTestMode.value = 'text'
      resetState()
      await loadAvailableModels(() => stale)
      if (stale) return
      if (isGrokAccount.value) {
        pickDefaultModelForMode()
        applyDefaultPromptForMode()
      }
    }
  }
)

watch(supportsOpenAIImageTest, (image) => {
  if (image && isFingerprint.value && !props.fingerprintOnly) testMode.value = 'default'
})

watch([testMode, supportsImageTest], () => {
  if (!isGrokAccount.value) testPrompt.value = ''
})

watch([testMode, selectedModelId, useCodex, fingerprintWarmup, fingerprintConcurrent], () => {
  if ((isOpenAIAccount.value || isDubiasAccount.value) && status.value !== 'connecting') resetState()
})

watch(grokTestMode, () => {
  if (!isGrokAccount.value) return
  testPrompt.value = ''
  clearMediaUploads()
  pickDefaultModelForMode()
  applyDefaultPromptForMode()
})

const loadAvailableModels = async (isStale: () => boolean) => {
  const account = props.account
  if (!account) return

  loadingModels.value = true
  availableModels.value = []
  selectedModelId.value = '' // Reset selection before loading
  try {
    const models = await adminAPI.accounts.getAvailableModels(account.id)
    if (isStale()) return
    availableModels.value = props.fingerprintOnly || isFingerprint.value
      ? models.filter(model => {
        const id = model.id.trim().toLowerCase()
        return !id.startsWith('gpt-image-') && !(id.startsWith('gemini-') && id.includes('image'))
      })
      : account.platform === 'gemini' || account.platform === 'antigravity'
        ? sortTestModels(models)
        : models
    // Default selection by platform
    if (availableModels.value.length > 0) {
      if (account.platform === 'gemini') {
        selectedModelId.value = availableModels.value[0].id
      } else {
        // Try to select Sonnet as default, otherwise use first model
        const sonnetModel = availableModels.value.find((m) => m.id.includes('sonnet'))
        selectedModelId.value = sonnetModel?.id || availableModels.value[0].id
      }
    }
  } catch (error) {
    if (isStale()) return
    console.error('Failed to load available models:', error)
    // Fallback to empty list
    availableModels.value = []
    selectedModelId.value = ''
  } finally {
    if (!isStale()) loadingModels.value = false
  }
}

const resetState = () => {
  status.value = 'idle'
  codexContext.value = undefined
  samples.value = []
  ranking.value = undefined
  diagnostic.value = undefined
  fingerprintProgress.value = ''
  fingerprintRunId.value = ''
  retryingSample.value = undefined
  fingerprintResultReceived = false
  outputLines.value = []
  streamingContent.value = ''
  errorMessage.value = ''
  generatedImages.value = []
  generatedAudios.value = []
  generatedVideos.value = []
  previewImageUrl.value = ''
}

const handleClose = () => {
  abortStream()
  emit('close')
}

const abortStream = () => {
  if (abortController) {
    abortController.abort()
    abortController = null
  }
}

onBeforeUnmount(abortStream)

const addLine = (text: string, className: string = 'text-gray-300') => {
  outputLines.value.push({ text, class: className })
  scrollToBottom()
}

const scrollToBottom = async () => {
  await nextTick()
  if (terminalRef.value) {
    terminalRef.value.scrollTop = terminalRef.value.scrollHeight
  }
}

const startTest = async (retrySample?: number) => {
  if (!props.account || !canStartTest.value) return

  if (retrySample != null) {
    if (!isFingerprint.value || !fingerprintRunId.value || !samples.value.some(s => s.sample === retrySample && s.error)) return
    retryingSample.value = retrySample
    fingerprintProgress.value = sampleLabel(retrySample)
    fingerprintResultReceived = false
    diagnostic.value = undefined
    errorMessage.value = ''
  } else {
    resetState()
    addLine(t('admin.accounts.startingTestForAccount', { name: props.account.name }), 'text-blue-400')
    addLine(t('admin.accounts.testAccountTypeLabel', { type: props.account.type }), 'text-gray-400')
    if (isGrokAccount.value) {
      const modeLabel =
        grokTestModeOptions.value.find((o) => o.value === grokTestMode.value)?.label || grokTestMode.value
      addLine(t('admin.accounts.grok.selectedTestMode', { mode: modeLabel }), 'text-gray-400')
    }
    addLine('', 'text-gray-300')
  }
  status.value = 'connecting'

  abortStream()

  const controller = new AbortController()
  abortController = controller

  try {
    const requestBody: {
      model_id: string
      prompt: string
      mode?: string
      use_codex?: boolean
      fingerprint_warmup?: boolean
      fingerprint_concurrent?: boolean
      fingerprint_retry?: { run_id: string; sample: number }
      image_data_url?: string
      audio_data_url?: string
    } = {
      model_id: showModelSelect.value ? selectedModelId.value : '',
      prompt: supportsPromptInput.value ? testPrompt.value.trim() : ''
    }
    if (isOpenAIAccount.value || isFingerprint.value) {
      if (isOpenAIAccount.value || isDubiasAccount.value) requestBody.mode = testMode.value
      if (supportsCodex.value && useCodex.value) requestBody.use_codex = true
      if (isFingerprint.value && fingerprintWarmup.value) requestBody.fingerprint_warmup = true
      if (isFingerprint.value && fingerprintConcurrent.value) requestBody.fingerprint_concurrent = true
      if (retrySample != null) requestBody.fingerprint_retry = { run_id: fingerprintRunId.value, sample: retrySample }
    }
    if (isGrokAccount.value) {
      // Always send explicit Grok mode. search/tts/stt/realtime are standalone
      // endpoints (no free-form model select). text/image/video use optional model.
      requestBody.mode = grokTestMode.value
      if (
        grokTestMode.value === 'search' ||
        grokTestMode.value === 'tts' ||
        grokTestMode.value === 'stt' ||
        grokTestMode.value === 'realtime'
      ) {
        requestBody.model_id = ''
      }
      if (uploadImageDataURL.value && (grokTestMode.value === 'image' || grokTestMode.value === 'video')) {
        requestBody.image_data_url = uploadImageDataURL.value
      }
      if (uploadAudioDataURL.value && grokTestMode.value === 'stt') {
        requestBody.audio_data_url = uploadAudioDataURL.value
      }
    }

    // Use the configured API base; EventSource does not support POST.
    const url = buildApiUrl(`/admin/accounts/${props.account.id}/test`)

    // Use fetch with streaming for SSE since EventSource doesn't support POST
    const response = await fetch(url, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${localStorage.getItem('auth_token')}`,
        'Content-Type': 'application/json',
        [ADMIN_UI_REQUEST_HEADER]: '1'
      },
      body: JSON.stringify(requestBody),
      signal: controller.signal
    })

    if (!response.ok) {
      const body = await response.json().catch(() => null)
      const message = typeof body?.message === 'string' ? body.message.slice(0, 512) : response.statusText
      throw new Error(['HTTP ' + response.status, message].filter(Boolean).join(' · '))
    }

    const reader = response.body?.getReader()
    if (!reader) {
      throw new Error(t('admin.accounts.grok.noResponseBody'))
    }

    const decoder = new TextDecoder()
    let buffer = ''

    while (true) {
      const { done, value } = await reader.read()
      if (controller.signal.aborted) return
      if (done && !buffer) break

      buffer += done ? decoder.decode() + '\n' : decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''

      for (const line of lines) {
        if (line.startsWith('data: ')) {
          const jsonStr = line.slice(6).trim()
          if (jsonStr) {
            try {
              const event = JSON.parse(jsonStr)
              handleEvent(event)
            } catch (e) {
              console.error('Failed to parse SSE event:', e)
            }
          }
        }
      }
    }
    if (status.value === 'connecting' && !isFingerprint.value) throw new Error(t('admin.accounts.dubias.interrupted'))
    if (isFingerprint.value && status.value === 'connecting') {
      throw new Error(t('admin.accounts.openai.fingerprint.interrupted'))
    }
  } catch (error: unknown) {
    if (controller.signal.aborted) return
    if (error instanceof DOMException && error.name === 'AbortError') {
      status.value = 'idle'
      return
    }
    status.value = 'error'
    const msg = error instanceof Error ? error.message : t('common.unknownError')
    errorMessage.value = msg
    scrollToBottom()
  } finally {
    if (abortController === controller) {
      abortController = null
      retryingSample.value = undefined
    }
  }
}

const sampleLabel = (index: number) => index === 0
  ? t('admin.accounts.openai.fingerprint.preliminary')
  : t('admin.accounts.openai.fingerprint.sample', { index })

const updateFingerprintProgress = (index: number) => {
  fingerprintProgress.value = index > 0 && fingerprintConcurrent.value && retryingSample.value == null
    ? t('admin.accounts.openai.fingerprint.progress', { count: samples.value.filter(s => s.sample > 0).length })
    : sampleLabel(index)
}

const showFingerprintSample = (data: FingerprintSample) => {
  const index = samples.value.findIndex(s => s.sample === data.sample)
  if (index < 0) samples.value.push(data)
  else samples.value[index] = data
  updateFingerprintProgress(data.sample)
  if (retryingSample.value == null) scrollToBottom()
  else if (!data.error) {
    // A new sample invalidates the previous ranking even if the stream cuts out.
    ranking.value = undefined
    if (!samples.value.some(s => s.error)) fingerprintRunId.value = ''
  }
}

// Build the clipboard report from the current cards, not an append-only log:
// a retried sample replaces its old error and the old tentative ranking.
const fingerprintReportLines = () => {
  const lines: string[] = []
  if (codexContext.value) lines.push(fingerprintContextLabel(codexContext.value, t))
  const missing = t('admin.accounts.openai.fingerprint.missing')
  for (const item of [...samples.value].sort((a, b) => a.sample - b.sample)) {
    const parts = [sampleLabel(item.sample)]
    if (item.error) {
      lines.push([...parts, item.error].join(' · '))
      if (item.diagnostic) lines.push(JSON.stringify(item.diagnostic, null, 2))
      continue
    }
    if (item.sample > 0) {
      parts.push(item.candidate || t('admin.accounts.openai.fingerprint.noCandidate'))
      parts.push(t('admin.accounts.openai.fingerprint.numbers', { parsed: item.parsed ?? 0, expected: item.expected }))
    }
    parts.push(t('admin.accounts.openai.fingerprint.usage', {
      input: item.input_tokens ?? missing,
      cached: item.cached_tokens ?? missing
    }))
    lines.push(parts.join(' · '))
  }
  const data = ranking.value
  if (!data) return lines
  const title = fingerprintRankingTitle(data, t)
  if (!title) {
    lines.push(data.decision === 'not_model'
      ? t('admin.accounts.openai.fingerprint.notModel')
      : t('admin.accounts.openai.fingerprint.insufficient', { count: data.used_outputs }))
    return lines
  }
  if (new Set(samples.value.map(s => s.family).filter(Boolean)).size > 1) {
    lines.push(t('admin.accounts.openai.fingerprint.disagreement'))
  }
  lines.push(title)
  data.results.forEach((candidate, index) => {
    const probability = data.decision !== 'scored' || candidate.probability == null ? '' : ' · ' + (candidate.probability * 100).toFixed(2) + '%'
    lines.push([index + 1, candidate.display_name + probability].join('. '))
  })
  return lines
}

const handleEvent = (event: {
  type: string
  data?: FingerprintSample | FingerprintResult | TestDiagnostic | DubiasContext | { run_id: string }
  code?: string
  text?: string
  model?: string
  success?: boolean
  error?: string
  image_url?: string
  audio_url?: string
  video_url?: string
  mime_type?: string
}) => {
  switch (event.type) {
    case 'test_start':
      if (isFingerprint.value) {
        if (retryingSample.value == null) addLine(t('admin.accounts.usingModel', { model: event.model }), 'text-cyan-400')
        break
      }
      addLine(t('admin.accounts.connectedToApi'), 'text-green-400')
      if (event.model) {
        addLine(t('admin.accounts.usingModel', { model: event.model }), 'text-cyan-400')
      }
      addLine(
        isGrokAccount.value
          ? grokTestMode.value === 'video'
            ? t('admin.accounts.sendingVideoRequest')
            : grokTestMode.value === 'image'
              ? t('admin.accounts.sendingImageRequest')
              : grokTestMode.value === 'search'
                ? t('admin.accounts.grok.sendingSearchRequest')
                : grokTestMode.value === 'tts'
                  ? t('admin.accounts.grok.sendingTTSRequest')
                  : grokTestMode.value === 'stt'
                    ? t('admin.accounts.grok.sendingSTTRequest')
                    : grokTestMode.value === 'realtime'
                      ? t('admin.accounts.grok.sendingRealtimeRequest')
                      : t('admin.accounts.sendingTestMessage')
          : supportsImageTest.value
            ? t('admin.accounts.sendingImageRequest')
            : t('admin.accounts.sendingTestMessage'),
        'text-gray-400'
      )
      addLine('', 'text-gray-300')
      addLine(t('admin.accounts.response'), 'text-yellow-400')
      break

    case 'fingerprint_context':
      if (event.data && 'source' in event.data) codexContext.value = event.data
      break

    case 'fingerprint_progress':
      if (event.data && !('stage' in event.data) && 'sample' in event.data) updateFingerprintProgress(event.data.sample)
      break

    case 'fingerprint_sample':
      if (event.data && !('stage' in event.data) && 'sample' in event.data) showFingerprintSample(event.data)
      break

    case 'fingerprint_retry':
      if (event.data && 'run_id' in event.data) fingerprintRunId.value = event.data.run_id
      break

    case 'fingerprint_result':
      if (event.data && 'decision' in event.data) {
        ranking.value = event.data
        fingerprintResultReceived = true
        scrollToBottom()
      }
      break

    case 'content':
      if (isFingerprint.value) break
      if (event.text) {
        streamingContent.value += event.text
        scrollToBottom()
      }
      break

    case 'image':
      if (event.image_url) {
        generatedImages.value.push({
          url: event.image_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.imageReceived', { count: generatedImages.value.length }), 'text-purple-300')
      }
      break

    case 'audio':
      if (event.audio_url) {
        generatedAudios.value.push({
          url: event.audio_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.audioReceived', { count: generatedAudios.value.length }), 'text-purple-300')
      }
      break

    case 'video':
      if (event.video_url) {
        generatedVideos.value.push({
          url: event.video_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.videoReceived', { count: generatedVideos.value.length }), 'text-purple-300')
      }
      break

    case 'status':
      if (event.text) {
        addLine(event.text, 'text-cyan-300')
      }
      break

    case 'test_complete':
      if (isFingerprint.value && event.success && !fingerprintResultReceived) {
        status.value = 'error'
        errorMessage.value = t('admin.accounts.openai.fingerprint.interrupted')
        break
      }
      // Move streaming content to output lines
      if (streamingContent.value) {
        addLine(streamingContent.value, 'text-green-300')
        streamingContent.value = ''
      }
      if (event.success) {
        status.value = 'success'
      } else {
        status.value = 'error'
        errorMessage.value = event.error || t('admin.accounts.testFailed')
      }
      break

    case 'error':
      if (event.data && 'stage' in event.data) diagnostic.value = event.data
      status.value = 'error'
      scrollToBottom()
      if (event.code === 'fingerprint_retry_unavailable') {
        fingerprintRunId.value = ''
        errorMessage.value = t('admin.accounts.openai.fingerprint.retryUnavailable')
      } else if (event.code === 'fingerprint_retry_busy') {
        errorMessage.value = t('admin.accounts.openai.fingerprint.retryBusy')
      } else {
        errorMessage.value = event.error || t('common.unknownError')
      }
      if (streamingContent.value) {
        addLine(streamingContent.value, 'text-green-300')
        streamingContent.value = ''
      }
      break
  }
}

const copyOutput = () => {
  const text = [
    ...outputLines.value.map(l => l.text),
    ...(isFingerprint.value ? fingerprintReportLines() : []),
    errorMessage.value,
    diagnostic.value && JSON.stringify(diagnostic.value, null, 2)
  ].filter(Boolean).join('\n')
  copyToClipboard(text, t('admin.accounts.outputCopied'))
}
</script>

<style>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.2s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
