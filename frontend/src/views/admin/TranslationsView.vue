<template>
  <AppLayout>
    <TablePageLayout>
      <template #actions>
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-2">
            <button v-for="provider in providers" :key="provider" type="button" class="btn btn-secondary gap-2"
              :aria-pressed="params.platform === provider" :class="{ 'ring-2 ring-primary-500': params.platform === provider }"
              @click="filterPlatform(provider)">
              <PlatformIcon :platform="provider" size="lg" />{{ platformDisplayName(provider) }}
            </button>
            <button class="btn btn-secondary" @click="load">{{ t('common.refresh') }}</button>
          </div>
          <button class="btn btn-primary" data-testid="add-translation" @click="openEditor()">+ {{ t('admin.accounts.createAccount') }}</button>
        </div>
      </template>
      <template #filters>
        <input v-model="params.search" type="search" class="input max-w-md" :placeholder="t('admin.accounts.searchAccounts')" @input="debouncedReload" />
      </template>
      <template #table>
        <DataTable :columns="columns" :data="accounts" :loading="loading" row-key="id">
          <template #cell-name="{ row }">
            <div class="flex items-center gap-2">
              <PlatformIcon :platform="row.platform" size="lg" />
              <div>
                <div class="font-medium">{{ row.name }}</div>
                <div class="text-xs text-gray-500 dark:text-gray-400">#{{ row.id }} · {{ platformDisplayName(row.platform) }}
                  <span v-if="row.platform === 'deepl'">{{ row.credentials?.deepl_plan === 'pro' ? 'Pro' : 'Free' }}</span>
                </div>
              </div>
            </div>
          </template>
          <template #cell-targets="{ row }">
            <div class="max-h-28 max-w-xs overflow-auto">
              <div v-for="(lang, model) in row.credentials?.translation_targets" :key="model" class="break-all font-mono text-xs">{{ model }} → {{ lang }}</div>
            </div>
          </template>
          <template #cell-groups="{ row }"><AccountGroupsCell :groups="row.groups || []" :max-display="3" /></template>
          <template #cell-status="{ row }">
            <div class="space-y-1">
              <AccountStatusIndicator :account="row" />
              <label class="flex items-center gap-1 text-xs">
                <input type="checkbox" :checked="row.schedulable" :disabled="busy" @click.prevent="toggle(row)" />
                {{ t('admin.accounts.schedulable') }}
              </label>
            </div>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex flex-wrap gap-2">
              <button class="btn btn-sm btn-secondary" @click="testing = row">{{ t('admin.accounts.testConnection') }}</button>
              <button class="btn btn-sm btn-secondary" data-testid="edit-translation" @click="openEditor(row)">{{ t('common.edit') }}</button>
              <button class="btn btn-sm btn-danger" @click="deleting = row">{{ t('common.delete') }}</button>
            </div>
          </template>
        </DataTable>
      </template>
      <template #pagination>
        <Pagination v-if="pagination.total" :page="pagination.page" :total="pagination.total" :page-size="pagination.page_size"
          @update:page="handlePageChange" @update:pageSize="handlePageSizeChange" />
      </template>
    </TablePageLayout>
    <BaseDialog v-if="editor" :show="true" :title="t(editor.id ? 'admin.accounts.editAccount' : 'admin.accounts.createAccount')" @close="closeEditor">
      <form class="space-y-4" @submit.prevent="save">
        <div class="flex gap-2">
          <button v-for="provider in providers" :key="provider" type="button" :data-testid="'platform-button-' + provider"
            :disabled="!!editor.id || busy" :aria-pressed="editor.platform === provider" class="btn flex-1 gap-2"
            :class="editor.platform === provider ? 'btn-secondary ring-2 ring-primary-500' : 'btn-secondary opacity-60'"
            @click="chooseProvider(provider)">
            <PlatformIcon :platform="provider" size="lg" />{{ platformDisplayName(provider) }}
          </button>
        </div>
        <label class="block"><span class="input-label">{{ t('admin.accounts.accountName') }}</span>
          <input v-model.trim="editor.name" class="input" required data-testid="translation-name" />
        </label>
        <TranslationAccountFields :key="editor.platform" v-model="editor.form" :platform="editor.platform" :editing="!!editor.id" />
        <GroupSelector v-model="editor.group_ids" :groups="groups" :platform="editor.platform" />
        <div class="grid gap-3 sm:grid-cols-3">
          <label><span class="input-label">{{ t('admin.accounts.concurrency') }}</span><input v-model.number="editor.concurrency" type="number" required min="1" class="input" /></label>
          <label><span class="input-label">{{ t('admin.accounts.priority') }}</span><input v-model.number="editor.priority" type="number" required class="input" /></label>
          <label><span class="input-label">{{ t('admin.accounts.billingRateMultiplier') }}</span><input v-model.number="editor.rate_multiplier" type="number" min="0" step="any" required class="input" /></label>
        </div>
        <div class="grid gap-3 sm:grid-cols-2">
          <div><span class="input-label">{{ t('admin.accounts.proxy') }}</span><ProxySelector v-model="editor.proxy_id" :proxies="proxies" /></div>
          <label><span class="input-label">{{ t('admin.accounts.expiresAt') }}</span><input v-model="editor.expiry" type="datetime-local" class="input" /></label>
          <label v-if="editor.id"><span class="input-label">{{ t('admin.accounts.columns.status') }}</span>
            <select v-model="editor.status" class="input">
              <option v-for="status in ['active', 'inactive', 'error']" :key="status" :value="status">{{ t('admin.accounts.status.' + status) }}</option>
            </select>
          </label>
          <label class="flex items-center gap-2 text-sm"><input v-model="editor.auto_pause_on_expired" type="checkbox" />{{ t('admin.accounts.autoPauseOnExpired') }}</label>
        </div>
        <label class="block"><span class="input-label">{{ t('admin.accounts.notes') }}</span><input v-model="editor.notes" class="input" /></label>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="closeEditor">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn btn-primary" :disabled="busy || !editor.name.trim()">{{ t('common.save') }}</button>
        </div>
      </form>
    </BaseDialog>
    <AccountTestModal :show="!!testing" :account="testing" @close="testing = null" />
    <ConfirmDialog :show="!!deleting" :title="t('admin.accounts.deleteAccount')" :message="t('admin.accounts.deleteConfirm', { name: deleting?.name })"
      :confirm-text="t('common.delete')" :danger="true" @confirm="remove" @cancel="deleting = null" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'
import { useTableLoader } from '@/composables/useTableLoader'
import { platformDisplayName } from '@/constants/platformCatalog'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTimeLocalInput, parseDateTimeLocalInput } from '@/utils/format'
import type { Account, AdminGroup, Proxy } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import AccountGroupsCell from '@/components/account/AccountGroupsCell.vue'
import AccountStatusIndicator from '@/components/account/AccountStatusIndicator.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import TranslationAccountFields from '@/components/account/TranslationAccountFields.vue'
import { isTranslationPlatform, loadTranslationForm, translationCredentials } from '@/components/account/translationAccount'

const { t } = useI18n()
const app = useAppStore()
const providers = ['google', 'deepl'] as const
type Provider = typeof providers[number]
const columns = computed(() => [
  { key: 'name', label: t('admin.accounts.columns.name') },
  { key: 'targets', label: t('admin.accounts.translation.targets') },
  { key: 'groups', label: t('admin.accounts.columns.groups') },
  { key: 'status', label: t('admin.accounts.columns.status') },
  { key: 'actions', label: t('admin.accounts.columns.actions') }
])
const groups = ref<AdminGroup[]>([])
const proxies = ref<Proxy[]>([])
const testing = ref<Account | null>(null)
const deleting = ref<Account | null>(null)
const busy = ref(false)
const { items: accounts, params, pagination, loading, load, reload, debouncedReload, handlePageChange, handlePageSizeChange } = useTableLoader<Account, { platform: string; search: string }>({
  initialParams: { platform: '', search: '' },
  async fetchFn(page, size, filters, options) {
    try {
      return await adminAPI.accounts.list(page, size, {
        platform: filters.platform || '__translation__', search: filters.search, sort_by: 'id', sort_order: 'desc'
      }, options)
    } catch (error) {
      if (options?.signal?.aborted) throw error
      app.showError(extractApiErrorMessage(error, t('admin.accounts.failedToLoad')))
      return { items: [], total: 0, page, page_size: size, pages: 0 }
    }
  }
})
function filterPlatform(platform: Provider) {
  params.platform = params.platform === platform ? '' : platform
  void reload()
}
function makeEditor(platform: Provider, account?: Account) {
  return {
    platform, form: loadTranslationForm(platform, account?.credentials), id: account?.id,
    name: account?.name ?? '', notes: account?.notes ?? '', proxy_id: account?.proxy_id ?? null,
    group_ids: [...(account?.group_ids ?? account?.groups?.map(group => group.id) ?? [])],
    concurrency: account?.concurrency ?? 10, priority: account?.priority ?? 1,
    rate_multiplier: account?.rate_multiplier ?? 1, status: account?.status ?? 'active',
    expiry: formatDateTimeLocalInput(account?.expires_at ?? null), originalExpiry: account?.expires_at ?? null,
    auto_pause_on_expired: account?.auto_pause_on_expired ?? true
  }
}
const editor = ref<ReturnType<typeof makeEditor> | null>(null)
async function openEditor(account?: Account) {
  try {
    const [groupList, proxyList, detail] = await Promise.all([
      adminAPI.groups.getAll(), adminAPI.proxies.getAllWithCount(), account ? adminAPI.accounts.getById(account.id) : undefined
    ])
    groups.value = groupList
    proxies.value = proxyList
    const platform = detail?.platform || params.platform || 'google'
    if (isTranslationPlatform(platform)) editor.value = makeEditor(platform, detail)
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.accounts.failedToLoad')))
  }
}
function chooseProvider(platform: Provider) {
  if (!editor.value || editor.value.id || editor.value.platform === platform) return
  Object.assign(editor.value, { platform, form: loadTranslationForm(platform), group_ids: [] })
}
function closeEditor() {
  if (!busy.value) editor.value = null
}
async function save() {
  const current = editor.value
  if (!current || busy.value || !current.name.trim()) return
  const { id, platform, form, expiry, originalExpiry, status, ...fields } = current
  const credentials = translationCredentials(platform, form, !!id)
  if (!credentials) return app.showError(t('admin.accounts.translation.invalid'))
  const expires_at = expiry === formatDateTimeLocalInput(originalExpiry) ? originalExpiry : parseDateTimeLocalInput(expiry)
  busy.value = true
  try {
    if (id) {
      await adminAPI.accounts.update(id, { ...fields, credentials, status, expires_at: expires_at ?? 0, proxy_id: fields.proxy_id ?? 0 })
    } else {
      await adminAPI.accounts.create({ ...fields, credentials, platform, type: 'apikey', expires_at })
      params.search = ''
      params.platform = ''
    }
    editor.value = null
    app.showSuccess(t(id ? 'admin.accounts.accountUpdated' : 'admin.accounts.accountCreated'))
    await (id ? load() : reload())
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t(id ? 'admin.accounts.failedToUpdate' : 'admin.accounts.failedToCreate')))
  } finally {
    busy.value = false
  }
}
async function toggle(account: Account) {
  if (busy.value) return
  busy.value = true
  try {
    await adminAPI.accounts.setSchedulable(account.id, !account.schedulable)
    await load()
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.accounts.failedToUpdate')))
  } finally {
    busy.value = false
  }
}
async function remove() {
  if (!deleting.value || busy.value) return
  busy.value = true
  try {
    await adminAPI.accounts.delete(deleting.value.id)
    deleting.value = null
    app.showSuccess(t('admin.accounts.accountDeleted'))
    if (accounts.value.length === 1 && pagination.page > 1) pagination.page--
    await load()
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.accounts.failedToDelete')))
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>
