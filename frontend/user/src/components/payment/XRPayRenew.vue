<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RotateCw } from 'lucide-vue-next'
import type { usePayment } from '../../composables/usePayment'
import { amountToCents, centsToAmount } from '../../utils/money'
import { xrCopy } from './xrpayConcurrentCopy'

const props = defineProps<{ checkout: ReturnType<typeof usePayment> }>()
const p = reactive(props.checkout)
const { locale } = useI18n()
const copy = computed(() => xrCopy(locale.value))
const dialog = ref<HTMLDialogElement>()
const accepted = ref(false)
const offer = computed(() => p.xrState?.state === 'quote' && p.xrState.payment_id === Number(p.paymentResult?.payment_id) ? p.xrState : null)
const standard = computed(() => {
  const cents = amountToCents(offer.value?.amount)
  return cents == null ? '—' : centsToAmount(cents - (offer.value?.step || 0))
})
watch(offer, value => {
  accepted.value = false
  if (!value) dialog.value?.close()
  else if (!dialog.value?.open) dialog.value?.showModal()
}, { flush: 'post' })
</script>

<template>
  <div class="xr-renew mt-4">
    <p class="text-sm mb-2">{{ copy.retry }}</p>
    <button type="button" class="reopen" :disabled="p.submitting" @click="p.xrAction('quote')"><RotateCw :size="15" aria-hidden="true" />{{ copy.quote }}</button>
    <p v-if="p.xrState && !offer" role="status" class="mt-2 text-sm">{{ copy[p.xrState.state] }} {{ p.xrTimeLeft }}</p>
    <Teleport to="body">
      <dialog ref="dialog" class="checkout-safety xr-restart" aria-labelledby="restart-title" @cancel.prevent="!p.submitting && p.clearXRState()">
        <div v-if="offer" class="grid min-h-0">
          <div class="safety-reading">
            <h2 id="restart-title" class="font-bold text-xl mb-4">{{ copy.quote }}</h2>
            <div class="summary"><span>{{ copy.before }}</span><strong>¥{{ p.alipayCheckAmount }}</strong></div>
            <div class="summary"><span>{{ copy.normal }}</span><strong>¥{{ standard }}</strong></div>
            <div class="summary"><span>{{ copy.add }}</span><strong>+¥{{ centsToAmount(offer.step || 0) }}</strong></div>
            <div class="summary total" aria-live="polite"><span>{{ copy.after }}</span><strong>¥{{ offer.amount }}</strong></div>
            <p class="mt-4 text-sm leading-relaxed">{{ copy.explain }} {{ copy.warning }}</p>
          </div>
          <footer class="safety-footer">
            <label><input v-model="accepted" type="checkbox" :disabled="p.submitting"><span>{{ copy.confirm }}</span></label>
            <div class="safety-actions">
              <button type="button" class="safety-cancel" :disabled="p.submitting" @click="p.clearXRState()">{{ copy.keep }}</button>
              <button type="button" class="safety-confirm" :disabled="!accepted || p.submitting" @click="p.xrAction('renew')">{{ copy.yes }}</button>
            </div>
          </footer>
        </div>
      </dialog>
    </Teleport>
  </div>
</template>

<style scoped src="../checkout/checkoutSafety.css"></style>
<style scoped>
.reopen { display: inline-flex; align-items: center; justify-content: center; min-height: 42px; gap: .5rem; border: 1px solid var(--ui-border); padding: .55rem 1rem; background: white; border-radius: .65rem; font-weight: 600; }
dialog.xr-restart[open] { display: block; width: min(32rem,calc(100vw - 28px)); overflow: auto; }
.xr-restart .safety-reading { padding: 1.25rem; }
.xr-restart .safety-actions { grid-template-columns: minmax(0,1fr) minmax(0,1.2fr); gap: .65rem; }
.xr-restart .safety-actions button { width: 100%; min-width: 0; min-height: 44px; padding-inline: 4px; font-size: clamp(14px,4vw,16px); }
@media (max-width: 640px) { dialog.xr-restart[open] { width: 100%; } }
.summary { display: flex; justify-content: space-between; align-items: baseline; gap: .75rem; margin-block: .5rem; font-variant-numeric: tabular-nums; }
.total { padding-top: .75rem; border-top: 1px solid #afd4da; }
.total strong { font-size: 1.4rem; }
</style>
