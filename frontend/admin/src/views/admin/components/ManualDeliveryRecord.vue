<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { AdminFulfillment, ManualDeliveryMark } from '@/api/types'
import { formatDate } from '@/utils/format'

defineProps<{ mark?: ManualDeliveryMark; delivery: AdminFulfillment }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="mark" class="my-2 space-y-1 rounded-lg border bg-muted/30 p-3 text-xs text-muted-foreground">
    <p class="font-medium text-foreground">{{ t('manualDelivery.record') }} · {{ t('order.status.' + mark.previous_status) }} → {{ t('order.status.delivered') }}</p>
    <p>{{ t('manualDelivery.operator', { id: delivery.delivered_by }) }} · {{ formatDate(delivery.delivered_at) }}</p>
    <p v-if="mark.procurement_id">{{ t('orderDetail.procurementTitle') }} #{{ mark.procurement_id }} · {{ t('procurement.status.' + mark.procurement_status) }} → {{ t('procurement.status.manual_delivered') }}</p>
    <p v-if="mark.released_stock">{{ t('manualDelivery.released', { count: mark.released_stock }) }}</p>
    <p class="whitespace-pre-wrap break-all text-sm text-foreground">{{ mark.remark }}</p>
  </div>
</template>
