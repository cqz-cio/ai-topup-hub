<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Shield, X } from 'lucide-vue-next'
import { xrAdjustment } from '../../utils/xrpayConcurrency'
import { xrCopy } from './xrpayConcurrentCopy'
import { xrpayFeeDetail } from '../../utils/xrpayReview'
import { alipayAmountCopy } from './alipayAmountCopy'

const props = defineProps<{ amount: string; version: number; payment?: Parameters<typeof xrpayFeeDetail>[1] }>()
const emit = defineEmits<{ dismiss: []; confirm: [version: number] }>()
const { locale } = useI18n()
const copy = computed(() => alipayAmountCopy(locale.value))
const adjustment = computed(() => xrAdjustment(props.payment))
const concurrentCopy = computed(() => xrCopy(locale.value))
const detail = computed(() => xrpayFeeDetail(props.amount, props.payment))
const dialog = ref<HTMLDialogElement>()
const heading = ref<HTMLElement>()
const accepted = ref(false)
const remaining = ref(3)
const ready = computed(() => remaining.value === 0 && accepted.value)
let timer: number | undefined
let deadline = Infinity
let previousOverflow = ''

function tick() {
  const left = deadline - performance.now()
  remaining.value = Math.max(0, Math.ceil(left / 1000))
  if (left > 0) timer = window.setTimeout(tick, Math.min(1000, Math.ceil(left)))
}

onMounted(() => {
  previousOverflow = document.documentElement.style.overflow
  dialog.value!.showModal()
  document.documentElement.style.overflow = 'hidden'
  heading.value?.focus({ preventScroll: true })
  deadline = performance.now() + 3000
  tick()
})

onBeforeUnmount(() => {
  window.clearTimeout(timer)
  dialog.value?.close()
  document.documentElement.style.overflow = previousOverflow
})

function confirm() {
  if (!ready.value || performance.now() < deadline) return
  emit('confirm', props.version)
}
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="checkout-safety" aria-labelledby="alipay-review-title" :aria-describedby="detail ? 'alipay-breakdown alipay-amount alipay-fee' : 'alipay-amount alipay-fee'" @cancel.prevent="emit('dismiss')">
      <header class="safety-bar">
        <span><Shield aria-hidden="true" /><b>π星卡社</b><i aria-hidden="true">·</i>{{ copy.brand }}</span>
        <button type="button" :aria-label="copy.cancel" class="safety-close" @click="emit('dismiss')"><X aria-hidden="true" /></button>
      </header>
      <div class="safety-reading" tabindex="0" :aria-label="copy.title" role="region">
        <div class="safety-intro">
          <h2 id="alipay-review-title" ref="heading" tabindex="-1" class="outline-none">{{ copy.title }}</h2>
        </div>
        <section class="safety-help">
          <p v-if="detail" id="alipay-breakdown" class="tabular-nums">
            <span class="inline-block">{{ copy.base }} {{ copy.amount(detail.base) }}</span>
            <span class="inline-block">+ {{ copy.surcharge }} ({{ detail.rate }}%) {{ copy.amount(adjustment?.original ?? detail.fee) }}</span>
            <span v-if="adjustment" class="inline-block">{{ adjustment.discount ? '−' : '+' }} {{ adjustment.discount ? concurrentCopy.minus : concurrentCopy.add }} {{ copy.amount(adjustment.change) }}</span>
          </p>
          <h3 id="alipay-amount" class="tabular-nums break-words"><template v-if="detail">{{ copy.total }} </template>{{ copy.amount(amount) }}</h3>
          <p>{{ copy.instruction }}</p>
          <p v-if="adjustment && !adjustment.discount">{{ concurrentCopy.change }}</p>
        </section>
        <section class="safety-age">
          <span class="safety-age-mark" aria-hidden="true">10%</span>
          <div><h3>{{ copy.mismatch }}</h3><p id="alipay-fee">{{ copy.fee }}</p></div>
        </section>
      </div>
      <footer class="safety-footer">
        <label><input v-model="accepted" type="checkbox" :disabled="remaining > 0"><span>{{ copy.consent }}</span></label>
        <div class="safety-actions">
          <button type="button" class="safety-cancel" @click="emit('dismiss')">{{ copy.cancel }}</button>
          <button type="button" class="safety-confirm" :disabled="!ready" @click="confirm">
            {{ remaining > 0 ? copy.wait(remaining) : copy.confirm }}
          </button>
        </div>
      </footer>
    </dialog>
  </Teleport>
</template>

<style scoped src="../checkout/checkoutSafety.css"></style>
