<template>
  <div @focusin="loadInitial" @pointerdown="loadInitial">
    <label class="input-label">{{ t('admin.accounts.openai.compactAccount') }}</label>
    <Select
      v-model="accountId"
      :options="options"
      :placeholder="t('admin.accounts.openai.compactAccountDefault')"
      :loading="loading"
      remote
      clearable
      @search="search"
    />
    <p v-if="failed" class="text-xs text-red-500">{{ t('admin.accounts.openai.compactAccountLoadFailed') }}</p>
    <p class="input-hint">{{ t('admin.accounts.openai.compactAccountHint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import Select from '@/components/common/Select.vue'

const { t } = useI18n()
const props = defineProps<{ sourceId?: number }>()
const accountId = defineModel<number | null>({ required: true })
const loading = ref(false)
const failed = ref(false)
const results = ref<{ value: number; label: string }[]>([])
let request: AbortController | undefined

const options = computed(() => {
  const rows = results.value.filter(row => row.value !== props.sourceId)
  const id = accountId.value
  return id && !rows.some(row => row.value === id) ? [{ value: id, label: '#' + id }, ...rows] : rows
})

function loadInitial() {
  if (!request || failed.value) void search('')
}

async function search(query: string) {
  request?.abort()
  request = new AbortController()
  const { signal } = request
  loading.value = true
  failed.value = false
  try {
    const page = await adminAPI.accounts.list(1, 30, {
      platform: 'openai', search: query.trim(), lite: '1', include_scheduler_score: '0',
      sort_by: 'name', sort_order: 'asc'
    }, { signal })
    if (signal.aborted) return
    results.value = page.items.map(({ id, name }) => ({ value: id, label: '#' + id + ' · ' + name }))
  } catch {
    if (!signal.aborted) failed.value = true
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

onBeforeUnmount(() => request?.abort())
</script>
