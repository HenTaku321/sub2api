<template>
  <BaseDialog show width="wide" :title="t('admin.modelEffects.pickAccount')" @close="$emit('close')">
    <SearchInput v-model="params.search" :placeholder="t('admin.accounts.searchAccounts')" @search="reload" />
    <div class="mt-3 text-sm text-gray-700 dark:text-gray-200">
      <p v-if="loading" class="py-8 text-center">{{ t('common.loading') }}</p>
      <div v-else-if="error" class="py-8 text-center">
        <p role="alert" class="mb-3 text-rose-600 dark:text-rose-400">{{ error }}</p>
        <button class="btn btn-secondary" @click="load()">{{ t('common.refresh') }}</button>
      </div>
      <p v-else-if="!items.length" class="py-8 text-center">{{ t('common.noOptionsFound') }}</p>
      <button
        v-for="row in items" v-else :key="row.id"
        class="flex w-full items-center gap-2 rounded-lg px-3 py-2.5 text-left hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50 dark:hover:bg-dark-700"
        :class="{ 'bg-primary-50 dark:bg-primary-900/20': row.id === selectedId }"
        :disabled="!supportsTextProbe(row)"
        @click="$emit('select', row)"
      >
        <span class="text-xs tabular-nums text-gray-500 dark:text-gray-400">#{{ row.id }}</span>
        <span class="flex-1 truncate font-medium">{{ row.name }}</span>
        <span v-if="!supportsTextProbe(row)" class="text-xs">{{ t('admin.modelEffects.unsupported') }}</span>
        <PlatformTypeBadge :platform="row.platform" :type="row.type" />
      </button>
    </div>
    <Pagination
      v-if="pagination.pages > 1" :page="pagination.page" :page-size="pagination.page_size"
      :total="pagination.total" :show-page-size-selector="false" @update:page="handlePageChange"
    />
  </BaseDialog>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { useTableLoader } from '@/composables/useTableLoader'
import type { AccountListItem } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import { supportsTextProbe } from '@/utils/textProbe'

defineProps<{ selectedId?: number }>()
defineEmits<{ close: []; select: [account: AccountListItem] }>()
const { t } = useI18n()
const error = ref('')
const { items, params, loading, pagination, handlePageChange, load, reload } = useTableLoader({
  initialParams: { search: '' },
  pageSize: 10,
  fetchFn: async (page, size, filters, options) => {
    error.value = ''
    try {
      return await adminAPI.accounts.list(page, size, {
        search: filters.search.trim(), lite: '1', include_scheduler_score: '0',
        sort_by: 'name', sort_order: 'asc'
      }, options)
    } catch (cause) {
      if (options?.signal?.aborted) throw cause
      error.value = extractApiErrorMessage(cause, t('admin.accounts.failedToLoad'))
      return { items: [], total: 0, page, page_size: size, pages: 0 }
    }
  }
})
onMounted(load)
</script>
