<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Shield, X } from 'lucide-vue-next'
import { alipayAmountCopy } from './alipayAmountCopy'

const props = defineProps<{ amount: string; version: number }>()
const emit = defineEmits<{ dismiss: []; confirm: [version: number] }>()
const { locale } = useI18n()
const copy = computed(() => alipayAmountCopy(locale.value))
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
    <dialog ref="dialog" class="checkout-safety" aria-labelledby="alipay-review-title" aria-describedby="alipay-amount alipay-fee" @cancel.prevent="emit('dismiss')">
      <header class="safety-bar">
        <span><Shield aria-hidden="true" /><b>π星卡社</b><i aria-hidden="true">·</i>{{ copy.brand }}</span>
        <button type="button" :aria-label="copy.cancel" class="safety-close" @click="emit('dismiss')"><X aria-hidden="true" /></button>
      </header>
      <div class="safety-reading" tabindex="0" :aria-label="copy.title" role="region">
        <div class="safety-intro">
          <h2 id="alipay-review-title" ref="heading" tabindex="-1" class="outline-none">{{ copy.title }}</h2>
        </div>
        <section class="safety-help">
          <h3 id="alipay-amount" class="tabular-nums break-words">{{ copy.amount(amount) }}</h3>
          <p>{{ copy.instruction }}</p>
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

<style scoped>
.checkout-safety {
  --space: clamp(16px, 4vw, 24px);
  width: min(440px, calc(100vw - 24px));
  max-height: calc(100vh - 32px);
  max-height: calc(100dvh - 32px);
  margin: auto;
  padding: 0;
  border: 1px solid var(--ui-border);
  border-radius: 18px;
  color: var(--ui-text-primary);
  background: var(--ui-bg-elevated);
  box-shadow: 0 18px 64px #0003;
  overflow: auto;
  overscroll-behavior: contain;
  overflow-wrap: anywhere;
  font-size: 14px;
  line-height: 1.6;
}
.checkout-safety::backdrop { background: rgb(10 18 24 / 54%); }
.safety-bar, .safety-bar span, .safety-close, .safety-age, .safety-footer label {
  display: flex;
  align-items: center;
  gap: 9px;
}
.safety-bar { justify-content: space-between; padding: 6px 10px 6px var(--space); border-bottom: 1px solid var(--ui-border); }
.safety-bar svg { width: 19px; height: 19px; flex: none; }
.safety-bar span svg { color: var(--ui-accent); }
.safety-close { width: 44px; height: 44px; justify-content: center; border-radius: 50%; }
.safety-close:hover { background: var(--ui-bg-page); }
.safety-reading { padding: var(--space); }
.safety-intro, .safety-help { text-align: center; }
.safety-intro h2 { font-size: 18px; font-weight: 650; }
.safety-help h3 { margin: 5px 0 8px; font-size: clamp(32px, 9vw, 42px); font-weight: 700; line-height: 1.3; }
.safety-help p { color: var(--ui-text-secondary, var(--ui-text-primary)); }
.safety-age {
  align-items: flex-start;
  margin-top: 18px;
  padding: 12px;
  background: color-mix(in srgb, var(--ui-warning) 9%, var(--ui-bg-page));
  border-radius: 10px;
}
.safety-age-mark, .safety-age h3 { font-weight: 700; }
.safety-age-mark { flex: none; white-space: nowrap; color: var(--ui-warning); font-variant-numeric: tabular-nums; }
.safety-age p { margin-top: 4px; font-size: 13px; }
.safety-footer { padding: 16px var(--space) var(--space); border-top: 1px solid var(--ui-border); }
.safety-footer label { align-items: flex-start; font-size: 13px; }
.safety-footer input { flex: none; width: 18px; height: 18px; margin-top: 1px; accent-color: var(--ui-accent); }
.safety-actions { margin-top: 16px; display: grid; grid-template-columns: 2fr 3fr; gap: 10px; }
.safety-actions button { border: 1px solid var(--ui-border); border-radius: 9px; padding: 10px 8px; min-height: 46px; font-weight: 650; }
.safety-actions .safety-confirm { background: var(--ui-accent); color: var(--ui-text-on-accent); border-color: transparent; }
.safety-actions button:disabled { opacity: .55; cursor: not-allowed; }
.checkout-safety :is(input, button):focus-visible { outline: 2px solid var(--ui-accent); outline-offset: 2px; }
</style>
