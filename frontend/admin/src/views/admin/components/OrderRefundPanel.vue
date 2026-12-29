<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminOrder } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { useAdminAuthStore } from '@/stores/auth'
import { formatMoney } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'

const props = defineProps<{ order: AdminOrder; refundable: number }>()
const emit = defineEmits<{ refunded: [id: number] }>()
const { t } = useI18n()
const auth = useAdminAuthStore()
const walletAllowed = computed(() => !!props.order.user_id && auth.hasPermission('POST:/admin/orders/:id/refund-to-wallet'))
const manualAllowed = computed(() => auth.hasPermission('POST:/admin/orders/:id/manual-refund'))
type Mode = 'wallet' | 'manual'
const mode = ref<Mode>(walletAllowed.value ? 'wallet' : 'manual')
const amount = ref('')
const remark = ref('')
const feeReturned = ref(false)
const error = ref('')
const busy = ref(false)
const completed = ref(false)
const summaryHeading = ref<HTMLElement | null>(null)
interface RefundReview {
  orderId: number
  orderNo: string
  userId?: number
  currency: string
  mode: Mode
  amount: string
  remark: string
  feeReturned: boolean
}
const review = ref<RefundReview | null>(null)
const allowed = (kind: Mode) => kind === 'wallet' ? walletAllowed.value : manualAllowed.value
function switchMode(kind: Mode) {
  if (busy.value || review.value || mode.value === kind) return
  mode.value = kind
  amount.value = ''
  remark.value = ''
  feeReturned.value = false
  error.value = ''
}
watch([walletAllowed, manualAllowed], () => {
  if (allowed(mode.value)) return
  review.value = null
  switchMode(walletAllowed.value ? 'wallet' : 'manual')
})

function normalizeAmount(raw: string) {
  if (!/^(?:\d+(?:\.\d{0,2})?|\.\d{1,2})$/.test(raw)) return null
  const [integer = '', fraction = ''] = raw.split('.')
  const whole = integer.replace(/^0+/, '') || '0'
  const decimals = fraction.padEnd(2, '0')
  const cents = Number(whole + decimals)
  return Number.isSafeInteger(cents) && cents > 0 ? whole + '.' + decimals : null
}

async function prepare() {
  if (busy.value || completed.value || review.value || !allowed(mode.value) || !props.refundable) return
  error.value = ''
  const value = normalizeAmount(amount.value.trim())
  if (!value) {
    error.value = t('operatorActions.amountInvalid')
    return
  }
  if (Number(value) > props.refundable) {
    error.value = t('admin.orders.refundExceeded')
    return
  }
  review.value = {
    orderId: props.order.id,
    orderNo: props.order.order_no,
    userId: props.order.user_id,
    currency: props.order.currency,
    mode: mode.value,
    amount: value,
    remark: remark.value.trim(),
    feeReturned: mode.value === 'manual' && feeReturned.value,
  }
  await nextTick()
  summaryHeading.value?.focus()
}
async function submit() {
  const entry = review.value
  if (!entry || busy.value || completed.value) return
  if (entry.orderId !== props.order.id || !allowed(entry.mode) || (entry.mode === 'wallet' && entry.userId !== props.order.user_id)) {
    review.value = null
    return
  }
  if (Number(entry.amount) > props.refundable) {
    review.value = null
    error.value = t('admin.orders.refundExceeded')
    return
  }
  busy.value = true
  error.value = ''
  try {
    const payload = { amount: entry.amount, remark: entry.remark || undefined }
    if (entry.mode === 'manual') {
      await adminAPI.manualRefundOrder(entry.orderId, { ...payload, payment_fee_refunded: entry.feeReturned })
    } else {
      await adminAPI.refundOrderToWallet(entry.orderId, payload)
    }
    completed.value = true
    notifySuccess(t(entry.mode === 'manual' ? 'admin.orders.manualRefundSuccess' : 'admin.orders.refundSuccess'))
    emit('refunded', entry.orderId)
  } catch (err: unknown) {
    error.value = err instanceof Error ? err.message : t('admin.orders.refundFailed')
  } finally {
    review.value = null
    feeReturned.value = false
    busy.value = false
  }
}
</script>

<template>
  <section class="min-w-0 space-y-3 rounded-xl border border-border bg-muted/20 p-4" :aria-label="t('admin.orders.refundCardTitle')">
    <h3 class="text-sm font-semibold text-foreground">{{ t('admin.orders.refundCardTitle') }}</h3>
    <p class="text-xs text-muted-foreground">{{ t('admin.orders.refundableAmount') }}　{{ formatMoney(refundable.toFixed(2), order.currency) }}</p>
    <p v-if="!walletAllowed && !manualAllowed" class="text-sm">{{ t('operatorActions.noPermission') }}</p>
    <p v-else-if="refundable <= 0" class="text-sm">{{ t('admin.orders.refundNoRemaining') }}</p>
    <div v-else-if="review" class="space-y-3 rounded-lg border border-border bg-background p-3">
      <h4 ref="summaryHeading" tabindex="-1" class="text-sm font-semibold">{{ t('operatorActions.preview') }}</h4>
      <dl class="grid gap-2 break-words text-sm sm:grid-cols-2">
        <div><dt class="text-muted-foreground">{{ t('admin.orders.detailOrderNo') }}</dt><dd class="break-all">{{ review.orderNo }}</dd></div>
        <div><dt class="text-muted-foreground">{{ t('admin.orders.table.amount') }}</dt><dd class="font-semibold">{{ formatMoney(review.amount, review.currency) }}</dd></div>
        <div><dt class="text-muted-foreground">{{ t('operatorActions.destination') }}</dt><dd>{{ review.mode === 'manual' ? t('operatorActions.manualDestination') : t('operatorActions.walletDestination', { id:review.userId }) }}</dd></div>
        <div><dt class="text-muted-foreground">{{ t('operatorActions.fee') }}</dt><dd>{{ t(review.feeReturned ? 'operatorActions.feeReturned' : 'operatorActions.feeUnchanged') }}</dd></div>
      </dl>
      <div class="flex flex-wrap gap-2">
        <Button type="button" variant="outline" :disabled="busy" @click="review = null">{{ t('operatorActions.back') }}</Button>
        <Button type="button" :disabled="busy || completed" @click="submit">{{ t(review.mode === 'manual' ? 'operatorActions.confirmManual' : 'operatorActions.confirmWallet') }}</Button>
      </div>
    </div>
    <template v-else>
      <div class="flex flex-wrap gap-2">
        <Button v-if="walletAllowed" type="button" size="sm" :variant="mode === 'wallet' ? 'default' : 'outline'" :aria-pressed="mode === 'wallet'" @click="switchMode('wallet')">{{ t('operatorActions.wallet') }}</Button>
        <Button v-if="manualAllowed" type="button" size="sm" :variant="mode === 'manual' ? 'default' : 'outline'" :aria-pressed="mode === 'manual'" @click="switchMode('manual')">{{ t('operatorActions.manual') }}</Button>
      </div>
      <p class="text-sm">{{ t(mode === 'manual' ? 'operatorActions.manualHint' : 'operatorActions.walletHint') }}</p>
      <form class="space-y-3" @submit.prevent="prepare">
        <div class="grid gap-2 sm:grid-cols-2">
          <Input v-model="amount" inputmode="decimal" :aria-label="t('admin.orders.refundAmountPlaceholder')" :placeholder="t('admin.orders.refundAmountPlaceholder')" />
          <Input v-model="remark" :aria-label="t('admin.orders.manualRefundReasonPlaceholder')" :placeholder="t('admin.orders.manualRefundReasonPlaceholder')" />
        </div>
        <label v-if="mode === 'manual'" class="flex cursor-pointer items-start gap-2 text-sm">
          <Checkbox v-model="feeReturned" class="mt-0.5" />
          <span>{{ t('admin.orders.paymentFeeRefunded') }}<span class="block text-xs text-muted-foreground">{{ t('admin.orders.paymentFeeRefundedHint') }}</span></span>
        </label>
        <Button type="submit" :disabled="completed || !amount.trim()">{{ t('operatorActions.preview') }}</Button>
      </form>
    </template>
    <p v-if="error" role="alert" class="text-sm text-destructive">{{ error }}</p>
  </section>
</template>
