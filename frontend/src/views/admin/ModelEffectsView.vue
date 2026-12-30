<template>
  <DubiasView effects @quick="openQuick" />
  <BaseDialog v-if="quick" :show="true" width="full" :title="t('admin.modelEffects.quick')" @close="closeQuick">
    <ModelEffectQuickTest />
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ModelEffectQuickTest from '@/components/admin/account/ModelEffectQuickTest.vue'
import DubiasView from './DubiasView.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const quick = computed(() => route.query.quick === '1' || !!route.query.account)
function openQuick(accountId?: number) {
  void router.replace({ query: { ...route.query, quick: '1', account: accountId?.toString() } })
}
function closeQuick() {
  void router.replace({ query: { ...route.query, quick: undefined, account: undefined } })
}
</script>
