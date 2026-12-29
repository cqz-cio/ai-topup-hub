<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock3, CircleCheck } from 'lucide-vue-next'
import type { usePayment } from '../../composables/usePayment'
import { xrCopy } from './xrpayConcurrentCopy'

const props = defineProps<{ checkout: ReturnType<typeof usePayment> }>()
const p = reactive(props.checkout)
const { locale } = useI18n()
const copy = computed(() => xrCopy(locale.value))
const dialog = ref<HTMLDialogElement>()
onMounted(() => dialog.value?.showModal())
const ready = computed(() => p.xrState?.state === 'ready')
const busy = computed(() => p.xrState?.state === 'waiting' || ready.value)
</script>

<template>
  <Teleport to="body">
  <dialog ref="dialog" v-if="p.xrState" class="xr-wait rounded-2xl border shadow-sm text-center"
    @cancel.prevent="!p.submitting && (busy ? p.xrAction('leave') : p.clearXRState())" aria-labelledby="xr-wait-title">
    <component :is="ready ? CircleCheck : Clock3" class="mx-auto mb-4" :size="34" aria-hidden="true" />
    <h2 id="xr-wait-title" class="font-bold text-xl" role="status">{{ copy[p.xrState.state] }}</h2>
    <p v-if="p.xrState.position" class="mt-2">{{ copy.position }} · {{ p.xrState.position }}</p>
    <p v-if="p.xrTimeLeft && (busy || ['limited', 'cooldown'].includes(p.xrState.state))" class="mt-5">
      {{ ready ? copy.hold : busy ? copy.estimate : copy.retryIn }}
      <strong class="block text-4xl mt-1 tabular-nums" role="timer">{{ p.xrTimeLeft }}</strong>
    </p>
    <p v-if="ready" class="mt-3 font-semibold tabular-nums">¥{{ p.xrState.amount }}</p>
    <p class="mt-4 text-sm leading-relaxed">{{ ready ? copy.slot : busy ? copy.reminder : copy.pause }}</p>
    <p v-if="p.xrError" role="alert" class="mt-3 text-sm">{{ p.xrError }}</p>
    <div class="mt-6 flex flex-wrap gap-3 justify-center">
      <button v-if="ready" type="button" class="primary" :disabled="p.submitting || p.xrTimeLeft === '00:00'" @click="p.xrAction('accept')">{{ copy.next }}</button>
      <button v-if="busy" type="button" :disabled="p.submitting" @click="p.xrAction('leave')">{{ copy.leave }}</button>
      <button v-else type="button" :disabled="p.submitting" @click="p.clearXRState()">{{ copy.back }}</button>
    </div>
  </dialog>
  </Teleport>
</template>

<style scoped>
.xr-wait::backdrop { background: rgba(9,50,66,.36); backdrop-filter: blur(5px); }
.xr-wait { position: fixed; inset: 0; margin: auto; width: min(calc(100vw - 24px), 29rem); max-height: calc(100dvh - 24px); overflow: auto; padding: clamp(1.25rem, 5vw, 2.25rem); color: var(--ui-accent, #103e40); background: rgba(248,254,255,.94); }
.xr-wait h2, .xr-wait p { text-wrap: balance; }
.xr-wait button { min-height: 44px; padding: .6rem 1.1rem; border: 1px solid #a6c9cb; border-radius: .65rem; font-weight: 600; background: white; }
.xr-wait .primary { background: #124b4d; color: white; }
.xr-wait button:disabled { opacity: .6; }
</style>
