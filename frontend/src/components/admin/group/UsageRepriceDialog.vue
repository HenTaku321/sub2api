<template>
  <BaseDialog :show="true" :title="tr('title') + ' · ' + group.name" width="full" @close="emit('close')">
    <fieldset
      :disabled="mode === 'preview' && busy && !!current"
      class="min-w-0 space-y-4 text-sm text-gray-700 dark:text-gray-200"
    >
      <div class="flex flex-wrap items-center gap-2">
        <button
          v-for="tab in ['preview', 'history'] as const"
          :key="tab"
          type="button"
          class="btn"
          :class="mode === tab ? 'btn-primary' : 'btn-secondary'"
          :disabled="busy"
          @click="switchTab(tab)"
        >
          {{ tr(tab) }}
        </button>
        <span v-if="mode === 'preview'" class="text-xs text-gray-500 dark:text-dark-300">{{
          tr('hint')
        }}</span>
      </div>
      <template v-if="mode === 'preview'">
        <p
          v-if="models.length"
          class="break-words rounded-lg bg-primary-50 px-3 py-2 text-primary-700 dark:bg-primary-900/25 dark:text-primary-300"
        >
          {{ tr('scope') }} · {{ models.join(' / ') }}
        </p>
        <form class="grid grid-cols-2 items-end gap-3 lg:grid-cols-7" @submit.prevent="preview()">
          <label>{{ tr('from') }}<input v-model="form.from" required type="date" class="input mt-1" /></label>
          <label>{{ tr('to') }}<input v-model="form.to" required type="date" class="input mt-1" /></label>
          <label
            >{{ tr('model') }}<input v-model.trim="form.model" class="input mt-1" :placeholder="tr('all')"
          /></label>
          <label
            >{{ tr('user')
            }}<input v-model="form.user" class="input mt-1" min="1" type="number" :placeholder="tr('all')"
          /></label>
          <label
            >{{ tr('account')
            }}<input v-model="form.account" class="input mt-1" min="1" type="number" :placeholder="tr('all')"
          /></label>
          <label
            >{{ tr('type')
            }}<select v-model="form.type" class="input mt-1">
              <option value="">{{ tr('all') }}</option>
              <option value="0">{{ tr('wallet') }}</option>
              <option value="1">{{ tr('sub') }}</option>
            </select></label
          >
          <button type="submit" class="btn btn-primary" :disabled="busy">
            {{ busy ? tr('check') : tr('preview') }}
          </button>
        </form>
      </template>
      <template v-else>
        <div v-if="tasks.length" class="max-h-44 space-y-1 overflow-auto">
          <button
            v-for="entry in tasks"
            :key="entry.id"
            class="flex w-full flex-wrap justify-between gap-2 rounded-lg px-3 py-2 text-left hover:bg-gray-100 dark:hover:bg-dark-700"
            :class="{ 'bg-primary-50 dark:bg-primary-900/30': entry.id === current?.id }"
            @click="openTask(entry.id)"
          >
            <span
              >#{{ entry.id }} · {{ new Date(entry.created_at).toLocaleString() }} · {{ tr('operator') }} #{{
                entry.actor_id
              }}</span
            >
            <span>{{ tr(entry.status) }} · {{ progress(entry) }}</span>
          </button>
        </div>
        <div
          v-if="current"
          class="flex flex-wrap items-center gap-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-800"
        >
          <strong>#{{ current.id }} · {{ tr(current.status) }}</strong
          ><span>{{ progress(current) }}</span>
          <span v-if="current.refresh_pending && !running">{{ tr('refresh') }}</span>
          <span v-if="current.error_code" class="text-red-500">{{ tr(current.error_code) }}</span>
          <button v-if="running" class="btn btn-secondary ml-auto" :disabled="busy" @click="cancel">
            {{ tr('stop') }}
          </button>
          <button
            v-else-if="current.status === 'failed' || current.skipped || current.status === 'cancelled'"
            class="btn btn-secondary ml-auto"
            :disabled="busy"
            @click="retry"
          >
            {{ tr('retry') }}
          </button>
        </div>
      </template>
      <p
        v-if="error"
        role="alert"
        class="rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-950/40 dark:text-red-300"
      >
        {{ error }}
      </p>
      <p
        v-else-if="!busy && (mode === 'preview' ? current?.total === 0 : !tasks.length && !current)"
        class="py-8 text-center text-gray-500"
      >
        {{ tr('empty') }}
      </p>
      <template v-if="current?.items?.length">
        <template v-if="mode === 'preview'">
          <div class="flex flex-wrap gap-2">
            <button
              v-for="key in categories"
              :key="key"
              class="rounded-lg border px-3 py-2"
              :class="
                category === key
                  ? 'border-primary-500 text-primary-600 dark:text-primary-300'
                  : 'border-gray-200 dark:border-dark-600'
              "
              @click="category = key"
            >
              {{ tr(key) }} · {{ byCategory(key).length }}
            </button>
          </div>
          <p v-if="category === 'review'" class="text-amber-700 dark:text-amber-300">{{ tr('unknown') }}</p>
          <div v-if="category !== 'skipped' && rows.length" class="flex flex-wrap gap-3 text-xs">
            <strong>{{ tr('selectModel') }}</strong>
            <label v-for="[model, items] of modelGroups" :key="model" class="inline-flex items-center gap-1"
              ><input
                type="checkbox"
                :checked="items.every((i) => selected.has(i.id))"
                :indeterminate="partial(items)"
                @change="toggle(items)"
              />{{ model }} ({{ items.length }})</label
            >
          </div>
        </template>
        <div class="max-h-80 overflow-auto rounded-xl border border-gray-200 dark:border-dark-600">
          <table class="w-full text-left text-xs tabular-nums">
            <thead class="sticky top-0 bg-gray-50 dark:bg-dark-800">
              <tr>
                <th v-if="canSelect">
                  <input
                    type="checkbox"
                    :aria-label="tr('selectAll')"
                    :checked="rows.length > 0 && rows.every((i) => selected.has(i.id))"
                    :indeterminate="partial(rows)"
                    @change="toggle(rows)"
                  />
                </th>
                <th v-for="key in ['details', 'owner', 'cost', 'delta', 'stats', 'effects']" :key="key">
                  {{ tr(key) }}
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="i in rows" :key="i.id" class="border-t border-gray-100 dark:border-dark-700">
                <td v-if="canSelect">
                  <input v-model="selected" type="checkbox" :value="i.id" :aria-label="'#' + i.id" />
                </td>
                <td>
                  <strong class="break-all">{{ i.model }}</strong>
                  <div v-if="i.upstream && i.upstream !== i.model" class="break-all text-gray-500">
                    ↳ {{ i.upstream }}
                  </div>
                  <div class="text-gray-500">
                    #{{ i.id }} · {{ new Date(i.created_at).toLocaleString() }} · {{ i.tokens }} tokens
                  </div>
                </td>
                <td>
                  #{{ i.user_id }} / #{{ i.account_id }}
                  <div>
                    {{ i.subscription_id ? tr('sub') + ' #' + i.subscription_id : tr('wallet') }} · Key #{{
                      i.key_id
                    }}
                  </div>
                </td>
                <td>{{ money(i.original) }} → {{ money(i.cost.TotalCost) }}</td>
                <td class="font-semibold">
                  {{
                    i.category === 'skipped' || ['skipped', 'cancelled'].includes(i.status || '')
                      ? '—'
                      : money(i.cost.ActualCost)
                  }}
                </td>
                <td>{{ money(i.account_cost) }}</td>
                <td class="max-w-56">
                  <strong v-if="i.status">{{ tr(i.status) }} </strong
                  ><span v-if="i.reason && i.reason !== 'unknown'" class="text-amber-600">{{
                    tr(i.reason)
                  }}</span
                  ><template v-else
                    >{{ i.effects?.map((e) => tr(e)).join(' · ') }}
                    <span v-if="i.account_quota">({{ money(i.account_quota) }})</span></template
                  >
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <details
          v-if="mode === 'preview' && totals.length"
          :open="negative > 0"
          class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800"
        >
          <summary class="cursor-pointer font-medium">
            {{ tr('summary') }} · {{ totals.length }}
            <span v-if="negative" class="text-red-600 dark:text-red-400">{{
              tr('negative', { count: negative })
            }}</span>
          </summary>
          <div class="mt-2 max-h-32 overflow-auto text-xs tabular-nums">
            <div v-for="u in totals" :key="u.id" class="flex flex-wrap gap-3 py-1">
              <b>#{{ u.id }}</b
              ><span v-if="u.wallet" :class="{ 'font-bold text-red-600 dark:text-red-400': u.after < 0 }"
                >{{ tr('wallet') }} {{ money(u.balance) }} → {{ money(u.after) }} (−{{
                  money(u.wallet)
                }})</span
              ><span v-if="u.sub">{{ tr('sub') }} +{{ money(u.sub) }}</span>
            </div>
          </div>
        </details>
      </template>
    </fieldset>
    <template v-if="mode === 'preview' && current?.total" #footer>
      <div class="w-full space-y-2 text-sm">
        <p v-if="expired" class="text-red-500">{{ tr('timeout') }}</p>
        <p class="text-amber-700 dark:text-amber-300">{{ tr('warning') }}</p>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="flex items-center gap-2"
            ><input v-model="ack" type="checkbox" :disabled="busy || expired || !selected.size" />{{ tr('ack') }}</label
          >
          <strong>{{ tr('selected', { count: selected.size, amount: money(amount) }) }}</strong>
          <button
            class="btn btn-primary"
            :disabled="busy || expired || !ack || !selected.size"
            @click="confirm"
          >
            {{ tr('confirm') }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
  <Teleport to="body"><TotpStepUpDialog :controller="stepUp" class="!z-[9999]" /></Teleport>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpBlocked, isStepUpCancelled } from '@/composables/useStepUp'
import BaseDialog from '@/components/common/BaseDialog.vue'
import {
  usageReprice,
  type RepriceFilter,
  type RepriceTask,
  type RepriceItem,
} from '@/api/admin/usageReprice'
import { extractApiErrorMessage } from '@/utils/apiError'
import type { AdminGroup } from '@/types'

const props = defineProps<{ group: AdminGroup; initial: RepriceFilter }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const { t } = useI18n()
const stepUp = useStepUp()
const tr = (key: string, args: Record<string, string | number> = {}) => t('admin.reprice.' + key, args)
const money = (n: number) => '$' + n.toFixed(8).replace(/0{1,6}$/, '')
const progress = (p: RepriceTask) =>
  tr('progress', { applied: p.applied, total: p.total, skipped: p.skipped, amount: money(p.amount) })
const categories = ['eligible', 'review', 'skipped'] as const
const category = ref<RepriceItem['category']>('eligible')
const mode = ref<'preview' | 'history'>('preview')
const current = ref<RepriceTask>()
const tasks = ref<RepriceTask[]>([])
const busy = ref(false),
  ack = ref(false),
  error = ref('')
const selected = ref(new Set<number>())
const models = ref(props.initial.models)
const localDay = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10)
const fields = (f: RepriceFilter) => ({
  from: localDay(new Date(f.start)),
  to: localDay(new Date(Date.parse(f.end) - 1)),
  model: f.model ?? '',
  user: String(f.user_id || ''),
  account: String(f.account_id || ''),
  type: String(f.billing_type ?? ''),
})
const form = reactive(fields(props.initial))
const now = ref(Date.now())
const expired = computed(() => !!current.value && now.value >= Date.parse(current.value.expires_at))
const running = computed(() => ['queued', 'running'].includes(current.value?.status ?? ''))
const byCategory = (cat: RepriceItem['category']) =>
  current.value?.items?.filter((i) => i.category === cat) ?? []
const rows = computed(() =>
  mode.value === 'preview' ? byCategory(category.value) : (current.value?.items ?? []),
)
const canSelect = computed(() => mode.value === 'preview' && category.value !== 'skipped')
const modelGroups = computed(() => {
  const groups = new Map<string, RepriceItem[]>()
  for (const row of rows.value) {
    if (!groups.has(row.model)) groups.set(row.model, [])
    groups.get(row.model)!.push(row)
  }
  return groups
})
const partial = (items: RepriceItem[]) =>
  items.some((i) => selected.value.has(i.id)) && !items.every((i) => selected.value.has(i.id))
function toggle(items: RepriceItem[]) {
  const remove = items.every((i) => selected.value.has(i.id))
  for (const item of items) {
    if (remove) selected.value.delete(item.id)
    else selected.value.add(item.id)
  }
}
const round = (n: number) => Math.round(n * 1e8) / 1e8
const totals = computed(() => {
  const map = new Map<number, { id: number; wallet: number; sub: number; balance: number; after: number }>()
  for (const i of current.value?.items ?? []) {
    if (!selected.value.has(i.id)) continue
    const u = map.get(i.user_id) ?? { id: i.user_id, wallet: 0, sub: 0, balance: i.balance, after: i.balance }
    if (i.billing_type === 1) u.sub = round(u.sub + i.cost.ActualCost)
    else {
      u.wallet = round(u.wallet + i.cost.ActualCost)
      u.after = round(i.balance - u.wallet)
    }
    map.set(i.user_id, u)
  }
  return [...map.values()]
})
const amount = computed(() => totals.value.reduce((sum, u) => sum + u.wallet + u.sub, 0))
const negative = computed(() => totals.value.filter((u) => u.wallet && u.after < 0).length)
watch(
  selected,
  () => {
    ack.value = false
  },
  { deep: true, flush: 'sync' },
)
let version = 0
function clear() {
  version++
  current.value = undefined
  selected.value.clear()
  ack.value = false
  error.value = ''
  busy.value = false
}
watch(form, clear, { flush: 'sync' })
function showError(e: unknown) {
  if (isStepUpCancelled(e)) return
  if (isStepUpBlocked(e)) {
    error.value = t('stepUp.notEnabled')
    return
  }
  error.value =
    (e as { reason?: string })?.reason === 'REPRICE_TOO_MANY'
      ? tr('limit')
      : extractApiErrorMessage(e, tr('error'))
}
async function preview(remaining?: Set<number>) {
  clear()
  const start = new Date(form.from + 'T00:00:00'),
    end = new Date(form.to + 'T00:00:00')
  end.setDate(end.getDate() + 1)
  if (!(end > start) || end.getTime() - start.getTime() > 366 * 86400000) {
    error.value = tr('dateError')
    return
  }
  const seq = version
  busy.value = true
  try {
    const result = await usageReprice.preview({
      group_id: props.group.id,
      models: models.value,
      start: start.toISOString(),
      end: end.toISOString(),
      model: form.model || undefined,
      user_id: Number(form.user) || undefined,
      account_id: Number(form.account) || undefined,
      billing_type: form.type === '' ? undefined : Number(form.type),
    })
    if (version !== seq) return
    // A re-run may return new requests or rows deliberately omitted the first time.
    // Only display items from the original selection until an explicit new search.
    if (remaining) {
      const items = result.items?.filter((i) => remaining.has(i.id)) ?? []
      current.value = { ...result, items, total: items.length }
    } else {
      current.value = result
    }
    selected.value = new Set(byCategory('eligible').map((i) => i.id))
    category.value = categories.find((key) => byCategory(key).length) ?? 'eligible'
  } catch (e) {
    if (version === seq) showError(e)
  } finally {
    if (version === seq) busy.value = false
  }
}
async function confirm() {
  if (!current.value || expired.value || !ack.value || busy.value || !selected.value.size) return
  busy.value = true
  const id = current.value.id,
    ids = [...selected.value]
  try {
    const queued = await stepUp.run(() => usageReprice.confirm(id, ids))
    await switchTab('history', queued.id)
  } catch (e) {
    showError(e)
    ack.value = false
  } finally {
    busy.value = false
  }
}
async function switchTab(tab: 'history' | 'preview', id?: number) {
  clear()
  mode.value = tab
  if (tab === 'preview') return preview()
  const seq = version
  busy.value = true
  try {
    const result = await usageReprice.list(props.group.id)
    if (seq !== version) return
    tasks.value = result
    const target = id ?? result[0]?.id
    if (target) await openTask(target)
  } catch (e) {
    if (seq === version) showError(e)
  } finally {
    if (seq === version) busy.value = false
  }
}
async function openTask(id: number) {
  const seq = ++version
  busy.value = true
  error.value = ''
  try {
    const task = await usageReprice.task(id)
    if (seq !== version) return
    current.value = task
    tasks.value = tasks.value.map((i) => (i.id === id ? task : i))
    if (task.applied && !running.value && !task.refresh_pending) emit('changed')
  } catch (e) {
    if (seq === version) showError(e)
  } finally {
    if (seq === version) busy.value = false
  }
}
async function cancel() {
  if (!current.value || busy.value) return
  busy.value = true
  const id = current.value.id
  try {
    const result = await stepUp.run(() => usageReprice.cancel(id))
    await openTask(result.id)
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}
function retry() {
  if (!current.value) return
  const filters = current.value.filters
  const remaining = new Set(current.value.items?.filter((i) => i.status !== 'applied').map((i) => i.id))
  models.value = filters.models ?? []
  Object.assign(form, fields(filters))
  mode.value = 'preview'
  void preview(remaining)
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void preview()
  timer = setInterval(() => {
    now.value = Date.now()
    if (
      mode.value === 'history' &&
      current.value &&
      !busy.value &&
      (running.value || current.value.refresh_pending)
    )
      void openTask(current.value.id)
  }, 3000)
})
onUnmounted(() => {
  stepUp.onCancel()
  version++
  clearInterval(timer)
})
</script>

<style scoped>
th,
td {
  padding: 0.65rem;
  vertical-align: middle;
}
th {
  white-space: nowrap;
}
input[type='checkbox'] {
  accent-color: var(--color-primary-600, #2563eb);
}
</style>
