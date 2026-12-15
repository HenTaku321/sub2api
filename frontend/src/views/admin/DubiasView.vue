<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="w-full sm:w-80">
            <SearchInput v-model="params.search" :placeholder="t('admin.accounts.searchAccounts')" @search="reload" />
          </div>
          <button type="button" class="btn btn-secondary" :disabled="loading" @click="load()">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
            {{ t('common.refresh') }}
          </button>
        </div>
      </template>
      <template #table>
        <DataTable :columns="columns" :data="accounts" :loading="loading">
          <template #cell-name="{ row }">
            <span class="font-medium text-gray-900 dark:text-white">{{ row.name }}</span>
            <span class="ml-2 text-xs text-gray-500">#{{ row.id }}</span>
          </template>
          <template #cell-platform="{ row }">
            <PlatformTypeBadge :platform="row.platform" :type="row.type" />
          </template>
          <template #cell-status="{ row }">
            {{ t('admin.accounts.status.' + row.status) }}
          </template>
          <template #cell-actions="{ row }">
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="!supportsDubias(row)"
              @click="selected = row"
            >
              <Icon name="beaker" size="sm" />
              {{ t('admin.accounts.openai.fingerprint.configure') }}
            </button>
          </template>
          <template #empty>
            <p class="py-8 text-center text-gray-500 dark:text-gray-400">
              {{ failed ? t('admin.accounts.failedToLoad') : t('empty.noData') }}
            </p>
          </template>
        </DataTable>
      </template>
      <template #pagination>
        <Pagination
          v-if="pagination.total > 0"
          :total="pagination.total"
          :page="pagination.page"
          :page-size="pagination.page_size"
          @update:page="handlePageChange"
          @update:page-size="handlePageSizeChange"
        />
      </template>
    </TablePageLayout>
    <AccountTestModal :show="!!selected" :account="selected" fingerprint-only @close="selected = null" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import { useTableLoader } from '@/composables/useTableLoader'
import type { AccountListItem } from '@/types'
import { supportsDubias } from '@/utils/dubias'

const { t } = useI18n()
const selected = ref<AccountListItem | null>(null)
const failed = ref(false)
const columns = computed(() => [
  { key: 'name', label: t('admin.accounts.columns.name') },
  { key: 'platform', label: t('admin.accounts.columns.platformType') },
  { key: 'status', label: t('admin.accounts.columns.status') },
  { key: 'actions', label: t('admin.accounts.columns.actions') }
])

const { items: accounts, params, pagination, loading, load, reload, handlePageChange, handlePageSizeChange } = useTableLoader({
  initialParams: { search: '' },
  fetchFn: async (page, size, filters, options) => {
    failed.value = false
    try {
      return await adminAPI.accounts.list(page, size, {
        platform: 'openai', lite: '1', include_scheduler_score: '0', search: filters.search.trim(),
        sort_by: 'name', sort_order: 'asc'
      }, options)
    } catch (error) {
      if (options?.signal?.aborted) throw error
      failed.value = true
      return { items: [], total: 0, page, page_size: size, pages: 0 }
    }
  }
})

onMounted(() => load())
</script>
