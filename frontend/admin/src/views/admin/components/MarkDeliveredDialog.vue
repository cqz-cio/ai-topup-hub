<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminOrder } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogScrollContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { useAdminAuthStore } from '@/stores/auth'
import { formatMoney, getLocalizedText } from '@/utils/format'
import { formatSkuDisplayLabel } from '@/utils/sku'
import { manualDeliveryTargets, markDeliveredPermission } from '@/utils/manualDelivery'
import { notifySuccess } from '@/utils/notify'

const props = defineProps<{ order: AdminOrder; targetId?: number }>()
const emit = defineEmits<{ close: []; success: [] }>()
const auth = useAdminAuthStore()
const { t, locale } = useI18n()
const loading = ref(true)
const error = ref('')
const busy = ref(false)
const options = ref<AdminOrder[]>([])
const selectedId = ref<number>()
const target = computed(() => options.value.find(o => o.id === selectedId.value))
const stock = computed(() => target.value?.items?.[0]?.fulfillment_type === 'auto')
const payload = ref('')
const remark = ref('')
const confirmed = ref(false)
const stockUnused = ref(false)
const ready = computed(() => !!target.value && !busy.value && !loading.value && !!remark.value.trim() &&
  confirmed.value && (!stock.value || stockUnused.value) && auth.hasPermission(markDeliveredPermission))

// The parent mounts a fresh dialog for each order. Never transfer an earlier
// selection to a replacement child when a background delivery just completed.
onMounted(async () => {
  const source = props.order
  try {
    const { data } = await adminAPI.getOrder(source.id)
    const fresh: AdminOrder = data.data
    if (fresh?.id !== source.id || fresh.order_no !== source.order_no) {
      error.value = t('manualDelivery.changed')
      return
    }
    const previous = manualDeliveryTargets(source)
    options.value = manualDeliveryTargets(fresh).filter(o =>
      (!props.targetId || props.targetId === o.id) &&
      previous.some(p => p.id === o.id && p.order_no === o.order_no && p.status === o.status))
    if (!options.value.length) error.value = t('manualDelivery.changed')
    if (options.value.length === 1) selectedId.value = options.value[0]?.id
  } catch (err: any) {
    error.value = err?.message || t('admin.orders.detailFetchFailed')
  } finally {
    loading.value = false
  }
})

watch(selectedId, () => {
  payload.value = remark.value = error.value = ''
  confirmed.value = stockUnused.value = false
})
watch([payload, remark], () => { confirmed.value = false })

async function submit() {
  const o = target.value
  if (!ready.value || !o) return
  busy.value = true
  error.value = ''
  try {
    await adminAPI.markDelivered(o.id, {
      parent_id: o.parent_id, order_no: o.order_no, expected_status: o.status,
      payload: payload.value.trim(), remark: remark.value.trim(),
      confirmed: confirmed.value, stock_unused: stock.value && stockUnused.value,
    })
    notifySuccess(t('manualDelivery.success'))
    emit('success')
  } catch (err: any) {
    confirmed.value = false
    error.value = err?.message || t('admin.orders.fulfillmentFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Dialog :open="true" @update:open="value => { if (!value && !busy) emit('close') }">
    <DialogScrollContent class="w-[calc(100vw-1rem)] max-w-xl gap-4 p-4 sm:p-6">
      <DialogHeader><DialogTitle>{{ t('manualDelivery.action') }}</DialogTitle></DialogHeader>
      <div v-if="loading" class="h-24 animate-pulse rounded-lg bg-muted" />
      <form v-else class="min-w-0 space-y-4 text-sm" @submit.prevent="submit">
        <div class="min-w-0 space-y-1 break-all text-xs text-muted-foreground">
          <div>{{ t('admin.orders.detailOrderNo') }} · #{{ order.id }} · {{ order.order_no }}</div>
          <div>{{ order.user_email || order.guest_email || (order.user_id ? '#' + order.user_id : '') }}</div>
        </div>
        <fieldset v-if="options.length" class="min-w-0 space-y-2" :disabled="busy">
          <legend v-if="options.length > 1" class="font-medium">{{ t('manualDelivery.choose') }}</legend>
          <label v-for="o in options" :key="o.id"
            class="flex min-w-0 items-start gap-2 rounded-lg border p-3"
            :class="o.id === selectedId ? 'border-primary/40 bg-muted/40' : 'cursor-pointer hover:bg-muted/30'">
            <input v-if="options.length > 1" v-model="selectedId" type="radio" name="child" :value="o.id" class="mt-1 accent-primary" />
            <span class="min-w-0 flex-1 space-y-1">
              <span v-if="o.parent_id" class="block break-all font-mono text-xs text-muted-foreground">#{{ o.id }} · {{ o.order_no }}</span>
              <span v-for="item in o.items" :key="item.id" class="block break-words font-medium">
                {{ getLocalizedText(item.title) }} × {{ item.quantity }}
                <span class="inline-block max-w-full break-all text-xs font-normal text-muted-foreground">{{ formatSkuDisplayLabel(item.sku_snapshot, locale) }}</span>
              </span>
              <span class="block text-xs text-muted-foreground">{{ t('order.status.' + o.status) }} · {{ formatMoney(o.total_amount, o.currency) }}</span>
            </span>
          </label>
        </fieldset>
        <template v-if="target">
          <label class="block space-y-1.5">
            <span class="font-medium">{{ t('manualDelivery.content') }}</span>
            <Textarea v-model="payload" :disabled="busy" maxlength="10000" rows="2" autocomplete="off" spellcheck="false" />
            <span class="block text-xs text-muted-foreground">{{ t('manualDelivery.fallback') }}</span>
          </label>
          <label class="block space-y-1.5">
            <span class="font-medium">{{ t('manualDelivery.remark') }}</span>
            <Textarea v-model="remark" :disabled="busy" maxlength="500" rows="2" required :placeholder="t('manualDelivery.example')" />
          </label>
          <p class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-relaxed text-amber-900">{{ t('manualDelivery.hint') }}</p>
          <label v-if="stock" class="flex items-start gap-2">
            <Checkbox v-model="stockUnused" :disabled="busy" class="mt-0.5" />{{ t('manualDelivery.stock') }}
          </label>
          <label class="flex items-start gap-2">
            <Checkbox v-model="confirmed" :disabled="busy" class="mt-0.5" />{{ t('manualDelivery.confirm') }}
          </label>
        </template>
        <p v-if="error" role="alert" class="break-words text-sm text-destructive">{{ error }}</p>
        <div class="flex justify-end gap-2">
          <Button type="button" variant="outline" :disabled="busy" @click="emit('close')">{{ t('manualDelivery.close') }}</Button>
          <Button type="submit" :disabled="!ready">{{ t('manualDelivery.submit') }}</Button>
        </div>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
