<template>
  <span class="break-all text-gray-600 dark:text-gray-300">
    {{ t('admin.accounts.upstreamRules.' + decision.rule_source) }} · {{ name }} ({{ decision.rule_id }})
    <span v-if="decision.rule_decision"> · {{ t('admin.ops.errorDetail.ruleDecisions.' + decision.rule_decision) }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpsUpstreamErrorEvent } from '@/api/admin/ops'

const props = defineProps<{ decision: NonNullable<OpsUpstreamErrorEvent['decision']> }>()
const { t, te } = useI18n()
const name = computed(() => {
  const d = props.decision
  const key = 'admin.accounts.upstreamRules.builtIns.' + d.rule_id + '.name'
  return d.rule_source === 'built_in' && te(key) ? t(key) : d.rule_name
})
</script>
