<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { Headset, Shield, X } from 'lucide-vue-next'
import { checkoutSafetyCopy } from './checkoutSafetyCopy'
import { openShopSupportContacts } from '../support/openShopSupport'

const emit = defineEmits<{ dismiss: []; confirm: [] }>()
const { locale } = useI18n()
const copy = computed(() => checkoutSafetyCopy(locale.value))
const about = useRouter().resolve('/about').href
const dialog = ref<HTMLDialogElement>()
const heading = ref<HTMLElement>()
const accepted = ref(false)
let finished = false
let previousOverflow = ''

onMounted(() => {
  previousOverflow = document.documentElement.style.overflow
  dialog.value!.showModal()
  document.documentElement.style.overflow = 'hidden'
  heading.value?.focus({ preventScroll: true })
})
onBeforeUnmount(() => {
  if (dialog.value?.open) dialog.value.close()
  document.documentElement.style.overflow = previousOverflow
})
function finish(confirmed: boolean) {
  if (finished || (confirmed && !accepted.value)) return
  finished = true
  dialog.value?.close()
  if (confirmed) emit('confirm')
  else emit('dismiss')
}
function contact(event: MouseEvent) {
  finish(false)
  if (openShopSupportContacts()) event.preventDefault()
}
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="checkout-safety" aria-labelledby="checkout-safety-title" @cancel.prevent="finish(false)">
      <header class="safety-bar">
        <span><Shield aria-hidden="true" /><b>π星卡社</b><i aria-hidden="true">·</i>{{ copy.brand }}</span>
        <button type="button" :aria-label="copy.close" class="safety-close" @click="finish(false)"><X aria-hidden="true" /></button>
      </header>
      <div class="safety-reading" tabindex="0" :aria-label="copy.title" role="region">
        <div class="safety-intro"><h2 id="checkout-safety-title" ref="heading" tabindex="-1">{{ copy.title }}</h2><p>{{ copy.lead }}</p></div>
        <section class="safety-risks">
          <h3>{{ copy.risksTitle }}</h3>
          <ol><li v-for="(risk, index) in copy.risks" :key="index"><span aria-hidden="true">0{{ index + 1 }}</span><p>{{ risk }}</p></li></ol>
        </section>
        <section class="safety-help">
          <h3>{{ copy.helpTitle }}</h3><p>{{ copy.help }}</p>
          <a :href="about" target="_blank" rel="noopener noreferrer" @click="contact"><Headset aria-hidden="true" />{{ copy.contact }}</a>
        </section>
        <section class="safety-age">
          <span class="safety-age-mark" aria-hidden="true">18+</span>
          <div><h3>{{ copy.ageTitle }}</h3><p>{{ copy.age }}</p></div>
        </section>
      </div>
      <footer class="safety-footer">
        <label><input v-model="accepted" type="checkbox"><span>{{ copy.consent }}</span></label>
        <div class="safety-actions">
          <button type="button" class="safety-cancel" @click="finish(false)">{{ copy.cancel }}</button>
          <button type="button" class="safety-confirm" :disabled="!accepted" @click="finish(true)">{{ copy.confirm }}</button>
        </div>
      </footer>
    </dialog>
  </Teleport>
</template>

<style scoped src="./checkoutSafety.css"></style>
