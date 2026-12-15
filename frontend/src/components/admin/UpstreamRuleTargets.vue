<template>
  <div class="space-y-2">
    <div v-if="modelValue.length" class="flex flex-wrap gap-1.5">
      <button
        v-for="id in modelValue" :key="id" type="button"
        class="flex max-w-full items-center gap-1 rounded-lg bg-primary-50 px-2 py-1 text-xs text-primary-700 dark:bg-primary-900/40 dark:text-primary-200"
        :title="t('common.delete')" @click="toggle(id)"
      >
        <span class="truncate">#{{ id }} {{ names[id] }}</span><Icon name="x" size="xs" />
      </button>
    </div>
    <input v-model="query" type="search" class="input w-full" :placeholder="t('admin.accounts.upstreamRules.search')" />
    <div class="max-h-32 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
      <p v-if="loading || error || !items.length" class="p-2 text-sm text-gray-500 dark:text-gray-400">
        {{ loading ? t('common.loading') : error || t('common.noData') }}
      </p>
      <label v-for="item in items" v-else :key="item.id" class="flex cursor-pointer items-center gap-2 px-3 py-1 hover:bg-gray-50 dark:hover:bg-dark-700">
        <input type="checkbox" :checked="modelValue.includes(item.id)" @change="toggle(item.id)" />
        <span class="text-xs text-gray-500 dark:text-gray-400">#{{ item.id }}</span>
        <span class="truncate">{{ item.name }}</span>
      </label>
    </div>
    <div v-if="pages > 1" class="flex items-center justify-end gap-3 text-xs">
      <button type="button" :disabled="page === 1 || loading" class="btn btn-secondary btn-sm" @click="page--">‹</button>
      {{ page }} / {{ pages }}
      <button type="button" :disabled="page >= pages || loading" class="btn btn-secondary btn-sm" @click="page++">›</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { list as listAccounts } from '@/api/admin/accounts'
import { list as listGroups } from '@/api/admin/groups'
import Icon from '@/components/icons/Icon.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ scope: 'group' | 'account'; modelValue: number[] }>()
const emit = defineEmits<{ (event: 'update:modelValue', ids: number[]): void }>()
const { t } = useI18n()
const query = ref('')
const page = ref(1)
const pages = ref(0)
const loading = ref(false)
const error = ref('')
const items = ref<{ id: number; name: string }[]>([])
const names = ref<Record<number, string>>({})

function toggle(id: number) {
  const selected = new Set(props.modelValue)
  if (selected.has(id)) selected.delete(id)
  else selected.add(id)
  emit('update:modelValue', [...selected])
}

watch(query, () => { page.value = 1 })
watch([page, query], ([current, text], _, onCleanup) => {
  const controller = new AbortController()
  const { signal } = controller
  loading.value = true
  error.value = ''
  const timer = setTimeout(async () => {
    try {
      const search = text.trim()
      const result = props.scope === 'account'
        ? await listAccounts(current, 20, { platform: 'openai', search, lite: 'true' }, { signal })
        : await listGroups(current, 20, { search }, { signal })
      if (signal.aborted) return
      items.value = result.items.map(({ id, name }) => ({ id, name }))
      for (const item of items.value) names.value[item.id] = item.name
      pages.value = result.pages
    } catch (err) {
      if (!signal.aborted) error.value = extractApiErrorMessage(err, t('common.error'))
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }, text ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
}, { immediate: true })
</script>
