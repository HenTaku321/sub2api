<template>
  <div class="flex h-full min-h-0 min-w-0 flex-col" :class="{ 'usage-errors': showOutcome }">
    <div class="flex min-h-0 flex-1 flex-col overflow-hidden" :class="flat ? '' : 'card'">
      <div :class="showOutcome ? 'flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-gray-200 px-4 py-2 text-xs dark:border-dark-700' : 'contents'">
        <slot name="toolbar" />
        <div v-if="showOutcome" class="flex items-center gap-3 text-gray-600 dark:text-gray-300">
          <button type="button" class="hover:text-primary-500" @click="setExpanded(true)">{{ t('admin.ops.errorLog.expandAll') }}</button>
          <button type="button" class="hover:text-primary-500" @click="setExpanded(false)">{{ t('admin.ops.errorLog.collapseAll') }}</button>
        </div>
        <IpGeoBatchToolbar
          v-if="visible('client_ip')"
          :class="{ '!shrink !flex-wrap !border-0 !p-0': showOutcome }"
          :ips="rows.map((r) => r.client_ip)"
          @failed="emit('ipGeoBatchFailed')"
        />
      </div>

      <DataTable
        :columns="columns"
        :data="tableRows"
        :row-key="rowKey"
        :full-width-row="isDetail"
        :sticky-actions-column="!showOutcome"
        :sticky-first-column="!showOutcome"
        :loading="loading"
        clickable-rows
        server-side-sort
        default-sort-key="created_at"
        default-sort-order="desc"
        @sort="onSort"
        @rowClick="openRow"
      >
        <template #full-row="{ row }">
          <OpsAttemptRows :row="row.parent" :now="now ?? Date.now()" :query="query" :account="account" :status="status"
            @open-detail="openRow(row.parent)">
            <button v-if="userClickable && row.parent.user_id && row.parent.user_email" type="button"
              class="text-primary-600 hover:underline dark:text-primary-400" :title="t('admin.usage.clickToViewBalance')"
              @click.stop="emit('userClick', row.parent.user_id, row.parent.user_email)">
              {{ row.parent.user_email }} #{{ row.parent.user_id }}
            </button>
            <span v-else-if="row.parent.user_id">{{ row.parent.user_email }} #{{ row.parent.user_id }}</span>
            <span v-if="row.parent.api_key_name">{{ row.parent.api_key_name }} {{ row.parent.api_key_deleted ? t('admin.ops.errorLog.keyDeletedBadge') : '' }}</span>
            <span v-if="row.parent.inbound_endpoint">{{ row.parent.inbound_endpoint }}{{ row.parent.upstream_endpoint && row.parent.upstream_endpoint !== row.parent.inbound_endpoint ? ' → ' + row.parent.upstream_endpoint : '' }}</span>
            <span>{{ getTypeBadge(row.parent).label }} · {{ t('usage.errors.categories.' + mapErrorCategory(row.parent.phase, row.parent.type)) }}</span>
            <span v-if="row.parent.severity">{{ row.parent.severity }}</span>
            <span v-if="row.parent.request_type">{{ formatRequestType(row.parent.request_type) }}</span>
            <span v-if="row.parent.status_code">HTTP {{ row.parent.status_code }}</span>
          </OpsAttemptRows>
        </template>
        <template #cell-outcome="{ row }">
          <span class="compact-field result" :data-outcome="row.outcome">
            <span class="h-2 w-2 shrink-0 rounded-full bg-current" />
            {{ t('admin.ops.errorLog.' + (row.outcome || 'unknownOutcome')) }}
          </span>
        </template>
        <template #cell-elapsed="{ row }">
          <div class="compact-field stamp">
            <span class="font-mono font-medium">{{ elapsedSeconds(row, now ?? Date.now()) || '—' }}</span>
            <span v-if="row.attempts?.length" class="sub">{{ switchLabel(row) }}</span>
          </div>
        </template>
        <template #cell-created_at="{ row }">
          <div v-if="showOutcome" class="compact-field stamp">
            <time class="font-mono" :title="row.request_id || row.client_request_id">{{ updateTime(row) }}</time>
            <div v-if="visible('client_ip') && row.client_ip" class="sub min-w-0" @click.stop>
              <IpGeoCell :ip="row.client_ip" compact />
            </div>
          </div>
          <span v-else
            class="error-time text-sm tabular-nums text-gray-600 dark:text-gray-400"
            :title="row.request_id || row.client_request_id"
          >{{ formatDateTime(row.created_at) }}</span>
        </template>

        <template #cell-type="{ row }">
          <span class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium" :class="getTypeBadge(row).className">
            {{ getTypeBadge(row).label }}
          </span>
        </template>

        <template #cell-endpoint="{ row }">
          <div class="max-w-[320px] space-y-1 text-xs">
            <div class="error-truncate break-all text-gray-700 dark:text-gray-300" :title="row.inbound_endpoint">
              <span class="font-medium text-gray-500 dark:text-gray-400">{{ t('usage.inbound') }}:</span>
              <span class="ml-1">{{ row.inbound_endpoint?.trim() || '-' }}</span>
            </div>
            <div v-if="row.upstream_endpoint" class="error-truncate break-all text-gray-700 dark:text-gray-300" :title="row.upstream_endpoint">
              <span class="font-medium text-gray-500 dark:text-gray-400">{{ t('usage.upstream') }}:</span>
              <span class="ml-1">{{ row.upstream_endpoint?.trim() || '-' }}</span>
            </div>
          </div>
        </template>

        <template #cell-platform="{ row }">
          <span class="text-sm text-gray-900 dark:text-white">{{ row.platform || '-' }}</span>
        </template>

        <template #cell-model="{ row }">
          <div v-if="showOutcome" class="compact-field space-y-0.5">
            <div class="truncate font-mono font-semibold" :title="row.requested_model || row.model || row.upstream_model">{{ row.requested_model || row.model || row.upstream_model || '—' }}</div>
            <div v-if="row.upstream_model && row.upstream_model !== (row.requested_model || row.model) && (row.requested_model || row.model)"
              class="sub truncate" :title="row.upstream_model">↳ {{ row.upstream_model }}</div>
          </div>
          <div v-else-if="hasModelMapping(row)" class="space-y-0.5 text-xs">
            <div class="error-truncate break-all font-medium text-gray-900 dark:text-white" :title="row.requested_model">{{ row.requested_model }}</div>
            <div class="error-truncate break-all text-gray-500 dark:text-gray-400" :title="row.upstream_model"><span class="mr-0.5">↳</span>{{ row.upstream_model }}</div>
          </div>
          <span v-else-if="displayModel(row)" class="error-truncate text-sm font-medium text-gray-900 dark:text-white" :title="displayModel(row)">{{ displayModel(row) }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-group="{ row }">
          <span
            v-if="row.group_id"
            class="inline-flex max-w-full items-center rounded px-2 py-0.5 text-xs font-medium bg-indigo-100 text-indigo-800 dark:bg-indigo-900 dark:text-indigo-200"
            :title="t('admin.ops.errorLog.id') + ' ' + row.group_id"
          >
            <span class="truncate" :title="row.group_name">{{ row.group_name || '#' + row.group_id }}</span>
          </span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-user="{ row }">
          <div v-if="row.user_id" class="error-user text-sm">
            <button
              v-if="userClickable && row.user_email"
              class="error-truncate font-medium text-primary-600 underline decoration-dashed underline-offset-2 transition-colors hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
              :title="row.user_email + ' · ' + t('admin.usage.clickToViewBalance')"
              @click.stop="emit('userClick', row.user_id, row.user_email)"
            >
              {{ row.user_email }}
            </button>
            <span v-else class="error-truncate font-medium text-gray-900 dark:text-white" :title="row.user_email">{{ row.user_email || '-' }}</span>
            <span class="ml-1 text-gray-500 dark:text-gray-400">#{{ row.user_id }}</span>
          </div>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-api_key="{ row }">
          <div v-if="row.api_key_id || row.api_key_name" class="text-sm">
            <span class="error-truncate text-gray-900 dark:text-white" :title="row.api_key_name">{{ row.api_key_name || '#' + row.api_key_id }}</span>
            <span
              v-if="row.api_key_deleted"
              class="ml-1 inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-rose-100 text-rose-600 ring-1 ring-inset ring-rose-200 dark:bg-rose-500/20 dark:text-rose-400 dark:ring-rose-500/30"
            >{{ t('admin.ops.errorLog.keyDeletedBadge') }}</span>
          </div>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-account="{ row }">
          <div v-if="showOutcome" class="compact-field space-y-0.5">
            <div v-if="visible('account')" class="truncate" :title="row.account_name">
              {{ row.account_id ? row.account_name || '#' + row.account_id : t('admin.ops.errorLog.unassigned') }}
            </div>
            <div v-if="accountInfo(row)" class="truncate" :class="{ sub: visible('account') }" :title="accountInfo(row)">{{ accountInfo(row) }}</div>
          </div>
          <span v-else-if="row.account_id"
            class="error-truncate text-sm text-gray-900 dark:text-white"
            :title="[row.account_name, t('admin.ops.errorLog.accountId') + ' ' + row.account_id].filter(Boolean).join(' · ')"
          >{{ row.account_name || '#' + row.account_id }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-category="{ row }">
          <span class="text-sm text-gray-900 dark:text-white">
            {{ t('usage.errors.categories.' + mapErrorCategory(row.phase, row.type)) }}
          </span>
        </template>

        <template #cell-status="{ row }">
          <OpsAttemptChain v-if="showOutcome" class="compact-field" :row="row" :open="isOpen(row)" :query="query" :account="account" :status="status" @click.stop="toggle(row)" />
          <div v-else class="flex items-center gap-1.5">
            <span class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium" :class="getStatusClass(row.status_code)">
              {{ row.status_code }}
            </span>
            <span
              v-if="row.severity"
              :class="['rounded px-1.5 py-0.5 text-[10px] font-medium', getSeverityClass(row.severity)]"
            >{{ row.severity }}</span>
            <span
              v-if="row.request_type != null && row.request_type > 0"
              class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium bg-gray-100 text-gray-800 dark:bg-dark-700 dark:text-gray-200"
            >{{ formatRequestType(row.request_type) }}</span>
          </div>
        </template>

        <template #cell-message="{ row }">
          <div v-if="showOutcome" class="compact-field space-y-0.5">
            <div class="truncate" :class="{ 'hover:underline': row.id > 0 }" :title="summary(row)">{{ summary(row) || '—' }}</div>
            <button type="button" class="trace-action" :aria-expanded="isOpen(row)"
              :title="t('admin.ops.errorLog.attempts')" @click.stop="toggle(row)">
              <span class="truncate">{{ actionLabel(row) }}</span>
              <svg class="h-3 w-3 shrink-0" :class="{ 'rotate-90': isOpen(row) }" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="m6 3 5 5-5 5" /></svg>
            </button>
          </div>
          <span v-else-if="summary(row)"
            class="error-message block max-w-[280px] truncate text-sm text-gray-600 dark:text-gray-400"
            :title="summary(row)"
          >{{ formatSmartMessage(summary(row)) || '-' }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-user_agent="{ row }">
          <span
            v-if="row.user_agent"
            class="block max-w-[320px] truncate text-sm text-gray-600 dark:text-gray-400"
            :title="row.user_agent"
          >{{ row.user_agent }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-client_ip="{ row }">
          <div @click.stop>
            <div v-if="row.client_ip">
              <span class="error-truncate text-sm font-mono text-gray-600 dark:text-gray-400" :title="row.client_ip">{{ row.client_ip }}</span>
              <IpGeoCell :ip="row.client_ip" />
            </div>
            <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
          </div>
        </template>

        <template #cell-actions="{ row }">
          <button v-if="row.id > 0"
            type="button"
            class="rounded p-1 text-gray-400 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-600 dark:hover:text-primary-400"
            :title="t('admin.ops.errorLog.details')"
            aria-haspopup="dialog"
            @click.stop="openRow(row)"
          >
            <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" /></svg>
          </button>
        </template>

        <template #empty><EmptyState :message="t('admin.ops.errorLog.noErrors')" /></template>
      </DataTable>
    </div>

    <div class="flex-shrink-0">
      <Pagination
        v-if="total > 0"
        :total="total"
        :page="page"
        :page-size="pageSize"
        @update:page="emit('update:page', $event)"
        @update:pageSize="emit('update:pageSize', $event)"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import OpsAttemptRows from './OpsAttemptRows.vue'
import OpsAttemptChain from './OpsAttemptChain.vue'
import { useI18n } from 'vue-i18n'
import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Pagination from '@/components/common/Pagination.vue'
import IpGeoCell from '@/components/common/IpGeoCell.vue'
import IpGeoBatchToolbar from '@/components/common/IpGeoBatchToolbar.vue'
import type { OpsErrorLog } from '@/api/admin/ops'
import type { Column } from '@/components/common/types'
import { getSeverityClass, formatDateTime } from '../utils/opsFormatters'
import { mapErrorCategory } from '@/utils/errorCategory'
import { mapErrorSortKey, statusCodeBadgeClass } from '@/utils/errorBadges'
import { accountChanges, elapsedSeconds, lastAttempt, remainingDelay } from '@/utils/opsAttempts'

const { t } = useI18n()

// 列序对齐管理端用量明细:身份(用户→Key→账号)→ 请求形态(平台→模型→端点→分组→类型)
// → 结果(状态→消息)→ 时间→UA→IP→操作
const allColumns = computed<Column[]>(() => [
  { key: 'user', label: t('admin.ops.errorLog.user') },
  { key: 'api_key', label: t('admin.ops.errorLog.apiKey') },
  { key: 'account', label: t('admin.ops.errorLog.account') },
  { key: 'platform', label: t('admin.ops.errorLog.platform') },
  { key: 'model', label: t('admin.ops.errorLog.model'), sortable: true },
  { key: 'endpoint', label: t('admin.ops.errorLog.endpoint') },
  { key: 'group', label: t('admin.ops.errorLog.group') },
  { key: 'type', label: t('admin.ops.errorLog.type') },
  { key: 'category', label: t('usage.errors.category') },
  { key: 'status', label: t('admin.ops.errorLog.status'), sortable: true },
  { key: 'message', label: t('admin.ops.errorLog.message') },
  { key: 'created_at', label: t('admin.ops.errorLog.time'), sortable: true },
  { key: 'user_agent', label: t('usage.userAgent') },
  { key: 'client_ip', label: t('admin.ops.errorLog.ip') },
  { key: 'actions', label: t('admin.ops.errorLog.action') },
])

function visible(key: string) {
  return !props.visibleColumnKeys || props.visibleColumnKeys.includes(key)
}

// 使用记录紧凑视图合并关联字段；运维弹窗保留原来的独立列。
const columns = computed<Column[]>(() => {
  const visibleColumns = allColumns.value.filter(c => visible(c.key))
  if (props.showOutcome) {
    const list: Column[] = [{ key: 'outcome', label: t('admin.ops.errorLog.result') }]
    if (visible('model')) list.push({ key: 'model', label: t('admin.ops.errorLog.modelUpstream'), sortable: true })
    if (visible('account') || visible('group')) {
      const name = visible('account') ? (visible('group') ? 'accountGroup' : 'account') : 'group'
      list.push({ key: 'account', label: t('admin.ops.errorLog.' + name) })
    }
    list.push(...visibleColumns.filter(c => ['user', 'api_key', 'platform', 'endpoint', 'type', 'category', 'user_agent'].includes(c.key)))
    if (visible('status')) list.push({ key: 'status', label: t('admin.ops.errorLog.attempts'), sortable: true })
    if (visible('message')) list.push({ key: 'message', label: t('admin.ops.errorLog.reasonAction') })
    if (visible('elapsed')) list.push({ key: 'elapsed', label: t('admin.ops.errorLog.duration'), class: 'text-right' })
    if (visible('created_at')) list.push({ key: 'created_at', label: t('admin.ops.errorLog.updated'), sortable: true })
    if (visible('actions')) list.push({ key: 'actions', label: '' })
    return list.map(c => ({ ...c, class: ('error-col-' + c.key + ' ' + (c.class || '')).trim() }))
  }
  if (!props.summaryFirst) return visibleColumns

  return [
    ...visibleColumns.filter((c) => c.key === 'created_at'),
    ...visibleColumns.filter((c) => c.key === 'message'),
    ...visibleColumns.filter((c) => c.key !== 'created_at' && c.key !== 'message'),
  ]
})

function isUpstreamRow(log: OpsErrorLog): boolean {
  const phase = String(log.phase || '').toLowerCase()
  const owner = String(log.error_owner || '').toLowerCase()
  return phase === 'upstream' && owner === 'provider'
}

function hasModelMapping(log: OpsErrorLog): boolean {
  const requested = String(log.requested_model || '').trim()
  const upstream = String(log.upstream_model || '').trim()
  return !!requested && !!upstream && requested !== upstream
}

function displayModel(log: OpsErrorLog): string {
  const upstream = String(log.upstream_model || '').trim()
  if (upstream) return upstream
  const requested = String(log.requested_model || '').trim()
  if (requested) return requested
  return String(log.model || '').trim()
}

function formatRequestType(type: number | null | undefined): string {
  switch (type) {
    case 1: return t('admin.ops.errorLog.requestTypeSync')
    case 2: return t('admin.ops.errorLog.requestTypeStream')
    case 3: return t('admin.ops.errorLog.requestTypeWs')
    default: return ''
  }
}

// 徽章配色对齐用量明细(UsageTable)的 bg-X-100/text-X-800 体系
function getTypeBadge(log: OpsErrorLog): { label: string; className: string } {
  const phase = String(log.phase || '').toLowerCase()
  const owner = String(log.error_owner || '').toLowerCase()

  if (isUpstreamRow(log)) {
    return { label: t('admin.ops.errorLog.typeUpstream'), className: 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200' }
  }
  if (phase === 'request' && owner === 'client') {
    return { label: t('admin.ops.errorLog.typeRequest'), className: 'bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200' }
  }
  if (phase === 'auth' && owner === 'client') {
    return { label: t('admin.ops.errorLog.typeAuth'), className: 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200' }
  }
  if (phase === 'account_auth') {
    return { label: t('admin.ops.errorLog.typeAccountAuth'), className: 'bg-orange-100 text-orange-800 dark:bg-orange-900 dark:text-orange-200' }
  }
  if (phase === 'routing' && owner === 'platform') {
    return { label: t('admin.ops.errorLog.typeRouting'), className: 'bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200' }
  }
  if (phase === 'internal' && owner === 'platform') {
    return { label: t('admin.ops.errorLog.typeInternal'), className: 'bg-gray-100 text-gray-800 dark:bg-dark-700 dark:text-gray-200' }
  }

  const fallback = phase || owner || t('common.unknown')
  return { label: fallback, className: 'bg-gray-100 text-gray-800 dark:bg-dark-700 dark:text-gray-200' }
}

interface Props {
  now?: number
  query?: string
  account?: number | null
  status?: number | null
  showOutcome?: boolean
  rows: OpsErrorLog[]
  total: number
  loading: boolean
  page: number
  pageSize: number
  /** 用户邮箱可点击(emit userClick),仅在有弹窗承接的使用方开启 */
  userClickable?: boolean
  /** 列设置:仅显示这些 key 的列;不传则全量 */
  visibleColumnKeys?: string[]
  /** 运维弹窗优先展示时间和响应内容 */
  summaryFirst?: boolean
  /** 嵌入统一卡片内使用：去掉自身卡片外观 */
  flat?: boolean
}

interface Emits {
  (e: 'openErrorDetail', id: number): void
  (e: 'update:page', value: number): void
  (e: 'update:pageSize', value: number): void
  (e: 'ipGeoBatchFailed'): void
  (e: 'sort', sortBy: string, sortOrder: 'asc' | 'desc'): void
  (e: 'userClick', userId: number, email?: string): void
}

const props = defineProps<Props>()
const emit = defineEmits<Emits>()

type DetailRow = { parent: OpsErrorLog }
const isDetail = (row: OpsErrorLog | DetailRow): row is DetailRow => 'parent' in row
const key = (row: OpsErrorLog) => row.attempt_trace_id || String(row.id)
const rowKey = (row: OpsErrorLog | DetailRow) => isDetail(row) ? 'attempts-' + key(row.parent) : key(row)
const expanded = ref(false)
const exceptions = reactive(new Set<string>())
const isOpen = (row: OpsErrorLog) => expanded.value !== exceptions.has(key(row))
function toggle(row: OpsErrorLog) {
  if (exceptions.has(key(row))) exceptions.delete(key(row))
  else exceptions.add(key(row))
}
function openRow(row: OpsErrorLog | DetailRow) {
  if (isDetail(row)) return
  if (row.id > 0) emit('openErrorDetail', row.id)
  else if (props.showOutcome) toggle(row)
}
const summary = (row: OpsErrorLog) => lastAttempt(row)?.message || row.message
const tableRows = computed(() => {
  if (!props.showOutcome) return props.rows
  const result: (OpsErrorLog | DetailRow)[] = []
  for (const row of props.rows) {
    result.push(row)
    if (isOpen(row)) result.push({ parent: row })
  }
  return result
})
function setExpanded(value: boolean) {
  expanded.value = value
  exceptions.clear()
}

function onSort(key: string, order: 'asc' | 'desc') {
  emit('sort', mapErrorSortKey(key), order)
}

const getStatusClass = statusCodeBadgeClass

function accountInfo(row: OpsErrorLog) {
  const id = visible('account') && row.account_id && row.account_name ? '#' + row.account_id : ''
  const group = visible('group') && (row.group_name || (row.group_id ? '#' + row.group_id : ''))
  return [id, group].filter(Boolean).join(' · ')
}

function updateTime(row: OpsErrorLog) {
  const at = row.outcome === 'live' && lastAttempt(row)?.at_unix_ms
  const date = new Date(at || row.created_at)
  if (!Number.isFinite(date.getTime())) return '—'
  const stamp = formatDateTime(date.toISOString())
  return date.toDateString() === new Date(props.now ?? Date.now()).toDateString() ? stamp.slice(-8) : stamp
}

function switchLabel(row: OpsErrorLog) {
  const count = accountChanges(row)
  return count ? t('admin.ops.errorLog.switchCount', { count }) : t('admin.ops.errorLog.noSwitch')
}

function actionLabel(row: OpsErrorLog) {
  const last = lastAttempt(row)
  const plan = last?.decision
  if (row.outcome === 'recovered') {
    return plan?.next_account_id ? t('admin.ops.errorLog.recoveredOn') + ' #' + plan.next_account_id : t('admin.ops.errorLog.recovered')
  }
  if (plan?.action === 'canceled') return t('admin.ops.errorDetail.actions.canceled')
  if (last?.kind === 'cyber' || mapErrorCategory(row.phase, row.type) === 'cyber') return t('admin.ops.errorLog.policyStop')
  if (plan?.action === 'stop') return t('admin.ops.errorDetail.actions.stop')
  if (row.outcome === 'failed') return t('admin.ops.errorLog.ended')
  if (row.outcome !== 'live') return t('admin.ops.errorLog.attempts')
  if (plan?.next_account_id) return t('admin.ops.errorLog.forwarding') + ' → #' + plan.next_account_id
  if (!plan) return t('admin.ops.errorLog.live')
  const retry = plan.action === 'retry'
  const count = retry ? plan.retry_count : plan.switch_count
  const limit = retry ? plan.retry_limit : plan.max_switches
  const wait = remainingDelay(row, props.now ?? Date.now())
  return t(retry ? 'admin.ops.errorLog.retrying' : 'admin.ops.errorLog.switching')
    + (count ? ' ' + count + (limit ? '/' + limit : '') : '')
    + (wait ? ' · ' + t('admin.ops.errorLog.waiting') + ' ' + wait + 's' : '')
}

function formatSmartMessage(msg: string): string {
  if (!msg) return ''

  if (msg.startsWith('{') || msg.startsWith('[')) {
    try {
      const obj = JSON.parse(msg)
      if (obj?.error?.message) return String(obj.error.message)
      if (obj?.message) return String(obj.message)
      if (obj?.detail) return String(obj.detail)
      if (typeof obj === 'object') return JSON.stringify(obj).substring(0, 150)
    } catch {
      // ignore parse error
    }
  }

  if (msg.includes('context deadline exceeded')) return t('admin.ops.errorLog.commonErrors.contextDeadlineExceeded')
  if (msg.includes('connection refused')) return t('admin.ops.errorLog.commonErrors.connectionRefused')
  if (msg.toLowerCase().includes('rate limit')) return t('admin.ops.errorLog.commonErrors.rateLimit')

  return msg.length > 200 ? msg.substring(0, 200) + '...' : msg
}
</script>

<style scoped>
/* 使用记录紧凑视图。主行始终在文档流内，按需增加列时由表格自身滚动。 */
.usage-errors :deep(.table-wrapper) { container-type: inline-size; }
.usage-errors :deep(.table-wrapper > table) { min-width: 100%; }
.usage-errors :deep(th) { white-space: nowrap; text-transform: none; letter-spacing: normal; }
.usage-errors :deep(th), .usage-errors :deep(td:not([colspan])) { padding: 0.75rem 0.5rem; }
.usage-errors :deep(td:not([colspan])) { font-size: 0.8125rem; }
.usage-errors :deep(.error-col-outcome:first-child) { padding-left: 1.25rem; width: 9%; }
.usage-errors :deep(.error-col-actions:last-child) { padding-right: 1rem; width: 3rem; }
.usage-errors :deep(.error-col-account),
.usage-errors :deep(.error-col-model),
.usage-errors :deep(.error-col-user),
.usage-errors :deep(.error-col-endpoint) { width: 15%; min-width: 8rem; max-width: 0; }
.usage-errors :deep(.error-col-api_key),
.usage-errors :deep(.error-col-user_agent) { width: 9%; min-width: 7rem; max-width: 0; }
.usage-errors :deep(.error-col-status) { width: 15%; min-width: 8.5rem; max-width: 0; }
.usage-errors :deep(.error-col-message) { min-width: 12rem; max-width: 0; }
.usage-errors :deep(.error-col-elapsed) { width: 7%; }
.usage-errors :deep(.error-col-created_at) { width: 9rem; min-width: 9rem; max-width: 0; }
.usage-errors :deep(th[aria-sort] > div > span:first-child) { white-space: normal; }
.usage-errors :deep(th[aria-sort] > div > span:last-child) { flex-shrink: 0; }
.usage-errors .stamp { @apply flex flex-col gap-0.5 tabular-nums; }
.usage-errors .sub { @apply text-xs leading-[18px] text-gray-500 dark:text-gray-400; }
.usage-errors .trace-action {
  @apply flex max-w-full items-center gap-1 text-xs leading-[18px] tabular-nums text-teal-700 hover:underline dark:text-teal-300;
}
.result { @apply inline-flex items-center gap-1.5 text-xs font-semibold text-gray-500 dark:text-gray-400; }
.result[data-outcome="failed"] { @apply text-red-600 dark:text-red-400; }
.result[data-outcome="recovered"] { @apply text-emerald-700 dark:text-emerald-400; }
.result[data-outcome="live"] { @apply text-sky-700 dark:text-sky-400; }
.result[data-outcome="live"] > span { @apply ring-4 ring-sky-400/15; }
.usage-errors :deep(tr:has(.result[data-outcome="live"])),
.usage-errors :deep(div:has(> div > [data-field="outcome"] .result[data-outcome="live"])) {
  @apply bg-sky-50 shadow-[inset_3px_0_0_0] shadow-sky-400 dark:bg-sky-400/[0.06];
}
@media (min-width: 768px) {
  .usage-errors .error-user { font-size: 0.8125rem; }
  .usage-errors .error-user > :last-child { margin-left: 0; font-size: 0.75rem; }
  .usage-errors .error-truncate { @apply block max-w-full truncate; }
}
@media (max-width: 767px) {
  /* 复用 DataTable 手机卡片和列设置，将结果、尝试链和详情按钮排入同一行。 */
  .usage-errors :deep(div:has(> div > [data-field="outcome"])),
  .usage-errors :deep(div:has(> .attempts)) { @apply m-0 rounded-none border-x-0 border-t-0 p-3; }
  .usage-errors :deep(div:has(> .attempts)) { @apply p-0; }
  .usage-errors :deep(div:has(> [data-field="outcome"])) {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) minmax(0, 1.4fr) auto;
    gap: 0.5rem;
    align-items: center;
  }
  .usage-errors :deep(div:has(> [data-field="outcome"]) > [data-field]) { margin: 0; }
  .usage-errors :deep([data-field]) { grid-column: 1 / -1; }
  .usage-errors :deep([data-field] > div) { font-size: 0.8125rem; }
  .usage-errors :deep([data-field]:has(.compact-field)) { display: block; }
  .usage-errors :deep([data-field]:has(.compact-field) > span) { @apply sr-only; }
  .usage-errors :deep([data-field]:has(.compact-field):not([data-field="account"]) > div) { text-align: left; }
  .usage-errors :deep([data-field="outcome"]) { grid-area: 1 / 1; }
  .usage-errors :deep([data-field="status"]) { grid-area: 1 / 2 / 2 / 4; }
  .usage-errors :deep(div:has(> [data-field="outcome"]) > div:not([data-field])) { grid-area: 1 / 4; @apply m-0 border-0 p-0; }
  .usage-errors :deep([data-field="model"]) { grid-area: 2 / 1 / 3 / 3; }
  .usage-errors :deep([data-field="account"]) { grid-area: 2 / 3 / 3 / 5; }
  .usage-errors :deep([data-field="created_at"]) { grid-column: 1 / 3; order: 1; }
  .usage-errors :deep([data-field="elapsed"]) { grid-column: 3 / 5; order: 2; }
  .usage-errors .stamp { @apply flex-row flex-wrap items-center gap-x-2 text-xs; }
  .usage-errors :deep([data-field="elapsed"] .stamp) { justify-content: flex-end; }
}
</style>
