<template>
  <BaseDialog :show="true" :title="label('title')" width="wide" @close="close">
    <div v-if="loading" class="py-8 text-center">{{ t('common.loading') }}</div>
    <div v-else-if="loadError" class="space-y-3 text-center">
      <p role="alert">{{ loadError }}</p>
      <button class="btn btn-secondary" @click="load">{{ t('common.tryAgain') }}</button>
    </div>
    <fieldset v-else :disabled="saving" class="min-w-0 space-y-4 text-sm text-gray-800 dark:text-gray-200">
      <div class="flex flex-wrap items-center gap-3">
        <p class="min-w-52 flex-1 text-gray-500 dark:text-gray-400">{{ label('description') }}</p>
        <button data-test="add" class="btn btn-primary btn-sm" :disabled="rules.length >= 100" @click="add">
          <Icon name="plus" size="sm" class="mr-1" />{{ label('add') }}
        </button>
      </div>
      <p v-if="!rules.length" class="py-3 text-center text-gray-500 dark:text-gray-400">{{ label('empty') }}</p>
      <section v-for="(rule, index) in rules" :key="rule.id" class="rounded-xl border border-gray-200 dark:border-dark-600">
        <div class="flex flex-wrap items-center gap-2 p-3">
          <span class="text-xs text-gray-500 dark:text-gray-400">{{ index + 1 }}</span>
          <button class="min-w-32 flex-1 truncate text-left font-medium" :aria-expanded="editing === rule.id" @click="edit(rule.id)">
            {{ rule.name || label('add') }}
            <span class="block truncate text-xs font-normal text-gray-500 dark:text-gray-400">
              {{ label(rule.scope) }} · {{ describe(rule) }}
            </span>
          </button>
          <label class="flex items-center gap-1 text-xs">
            <input v-model="rule.enabled" type="checkbox" />{{ t('common.active') }}
          </label>
          <button class="p-1 disabled:opacity-30" :title="label('up')" :disabled="index === 0" @click="move(index, -1)"><Icon name="arrowUp" size="sm" /></button>
          <button class="p-1 disabled:opacity-30" :title="label('down')" :disabled="index === rules.length - 1" @click="move(index, 1)"><Icon name="arrowDown" size="sm" /></button>
          <button class="p-1 text-primary-600 dark:text-primary-400" :title="t('common.edit')" @click="edit(rule.id)"><Icon name="edit" size="sm" /></button>
          <button class="p-1 text-red-600 dark:text-red-400" :title="t('common.delete')" @click="deleting = rule"><Icon name="trash" size="sm" /></button>
        </div>
        <div v-if="editing === rule.id" class="grid gap-3 border-t border-gray-100 p-4 dark:border-dark-600 sm:grid-cols-2">
          <label>{{ t('common.name') }}
            <input v-model="rule.name" data-test="name" class="input mt-1 w-full" maxlength="80" />
          </label>
          <label>{{ label('scope') }}
            <select v-model="rule.scope" class="input mt-1 w-full" @change="rule.scope_ids = []">
              <option v-for="scope in ['global', 'group', 'account']" :key="scope" :value="scope">{{ label(scope) }}</option>
            </select>
          </label>
          <UpstreamRuleTargets v-if="rule.scope !== 'global'" :key="rule.scope" v-model="rule.scope_ids" :scope="rule.scope" class="sm:col-span-2" />
          <label>{{ label('action') }}
            <select v-model="rule.action" class="input mt-1 w-full">
              <option value="switch">{{ label('switch') }}</option>
              <option value="return">{{ label('return') }}</option>
            </select>
          </label>
          <label v-if="rule.action === 'switch'">{{ label('limit') }}
            <input v-model.number="rule.max_switches" class="input mt-1 w-full" type="number" min="0" max="100" />
          </label>
          <p class="text-xs text-gray-500 dark:text-gray-400 sm:col-span-2">{{ label('conditions') }}</p>
          <label>error.code<input v-model="rule.error_code" class="input mt-1 w-full font-mono" /></label>
          <label>{{ label('pattern') }}<input v-model="rule.pattern" class="input mt-1 w-full font-mono" /></label>
          <label class="sm:col-span-2">{{ label('keywords') }}
            <textarea v-model="rule.keywordText" data-test="keywords" rows="2" class="input mt-1 w-full" />
          </label>
          <p v-if="!rule.error_code.trim() && !rule.pattern && !rule.keywordText.trim()" class="text-xs text-amber-700 dark:text-amber-300 sm:col-span-2">
            {{ label('broad') }}
          </p>
        </div>
      </section>
      <div class="space-y-2 rounded-xl bg-gray-50 p-4 dark:bg-dark-700">
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ label('previewHint') }}</p>
        <textarea v-model="body" data-test="sample" rows="3" class="input w-full font-mono text-xs" :placeholder="label('sample')" />
        <div class="flex flex-wrap items-center gap-2">
          <input v-model.number="groupId" type="number" min="1" class="input min-w-28 flex-1" :placeholder="label('groupId')" />
          <input v-model.number="accountId" type="number" min="1" class="input min-w-28 flex-1" :placeholder="label('accountId')" />
          <button class="btn btn-secondary" data-test="preview" :disabled="testing || !body.trim()" @click="preview">{{ label('preview') }}</button>
        </div>
        <p v-if="match !== undefined" role="status" class="break-words font-medium">
          {{ match ? t('admin.accounts.upstreamRules.matched', { name: match.name }) + ' · ' + describe(match) : label('miss') }}
        </p>
      </div>
    </fieldset>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button class="btn btn-secondary" :disabled="saving" @click="close">{{ t('common.cancel') }}</button>
        <button data-test="save" class="btn btn-primary" :disabled="loading || !!loadError || saving" @click="save">
          {{ t(saving ? 'common.saving' : 'common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
  <ConfirmDialog
    :show="!!deleting" :title="t('common.delete')" :message="t('admin.accounts.upstreamRules.remove', { name: deleting?.name || label('add') })"
    danger @cancel="deleting = null" @confirm="remove"
  />
</template>

<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { loadRules, previewRules, saveRules, type RuleMatch, type UpstreamErrorRule } from '@/api/admin/upstreamErrorRules'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import UpstreamRuleTargets from './UpstreamRuleTargets.vue'

type Draft = Omit<UpstreamErrorRule, 'keywords'> & { keywordText: string }
const emit = defineEmits<{ (event: 'close'): void }>()
const { t } = useI18n()
const app = useAppStore()
const label = (key: string) => t('admin.accounts.upstreamRules.' + key)
const rules = ref<Draft[]>([])
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const editing = ref('')
const deleting = ref<Draft | null>(null)
const body = ref('')
const groupId = ref<number | ''>('')
const accountId = ref<number | ''>('')
const match = ref<RuleMatch | null>()
const testing = ref(false)
let revision = 0

watch([rules, body, groupId, accountId], () => {
  revision++
  match.value = undefined
}, { deep: true })

function describe(rule: RuleMatch) {
  if (rule.action === 'return') return label('return')
  const count = rule.max_switches
  return label('switch') + ' · ' + (count ? t('admin.accounts.upstreamRules.count', { count }) : label('gateway'))
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    rules.value = (await loadRules()).map(({ keywords, ...rule }) => ({ ...rule, keywordText: keywords.join('\n') }))
  } catch (err) {
    loadError.value = extractApiErrorMessage(err, t('common.error'))
  } finally {
    loading.value = false
  }
}
onMounted(load)

function close() {
  if (!saving.value) emit('close')
}
function edit(id: string) {
  editing.value = editing.value === id ? '' : id
}
function add() {
  const id = Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-')
  rules.value.push({ id, name: '', enabled: true, scope: 'global', scope_ids: [], error_code: '', pattern: '', keywordText: '', action: 'switch', max_switches: 1 })
  editing.value = id
}
function remove() {
  rules.value = rules.value.filter(rule => rule.id !== deleting.value?.id)
  deleting.value = null
}
function move(index: number, direction: number) {
  const [rule] = rules.value.splice(index, 1)
  rules.value.splice(index + direction, 0, rule)
}
function serialize(): UpstreamErrorRule[] {
  return rules.value.map(({ keywordText, ...rule }, i) => {
    if (!rule.name.trim() || (rule.scope !== 'global' && !rule.scope_ids.length) ||
      (rule.action === 'switch' && (!Number.isInteger(rule.max_switches) || rule.max_switches < 0 || rule.max_switches > 100))) {
      editing.value = rule.id
      throw new Error(t('admin.accounts.upstreamRules.invalid', { index: i + 1 }))
    }
    return {
      ...rule,
      max_switches: rule.action === 'return' ? 1 : rule.max_switches,
      keywords: keywordText.split('\n').map(k => k.trim()).filter(Boolean)
    }
  })
}
async function preview() {
  const current = revision
  testing.value = true
  match.value = undefined
  try {
    const result = await previewRules(serialize(), {
      body: body.value, group_id: groupId.value || undefined, account_id: accountId.value || undefined
    })
    if (current === revision) match.value = result
  } catch (err) {
    if (current === revision) app.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    testing.value = false
  }
}
async function save() {
  saving.value = true
  try {
    await saveRules(serialize())
    app.showSuccess(t('common.saved'))
    emit('close')
  } catch (err) {
    app.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    saving.value = false
  }
}
</script>
