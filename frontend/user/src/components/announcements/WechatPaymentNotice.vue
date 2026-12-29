<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { openShopSupportContacts } from '../support/openShopSupport'
import { paymentNoticeCopy } from './paymentNoticeCopy'

defineProps<{ guideTitle: string | null }>()
const emit = defineEmits<{ dismiss: []; guide: [] }>()
const { locale } = useI18n()
const copy = computed(() => paymentNoticeCopy(locale.value))
const contactHref = useRouter().resolve({ path: '/about', hash: '#about-contact-title' }).href
const dialog = ref<HTMLDialogElement>()
const heading = ref<HTMLElement>()
let finished = false

onMounted(() => {
  dialog.value?.showModal()
  heading.value?.focus({ preventScroll: true })
})
onBeforeUnmount(() => { if (dialog.value?.open) dialog.value.close() })

function finish(showGuide = false) {
  if (finished) return
  finished = true
  dialog.value?.close()
  if (showGuide) emit('guide')
  else emit('dismiss')
}
function contact(event: MouseEvent) {
  finish()
  if (openShopSupportContacts()) event.preventDefault()
}
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="pay-entry" @cancel.prevent="finish()" aria-labelledby="pe-title" aria-describedby="pe-intro pe-eta">
      <header class="pe-head">
        <svg class="pe-tide" aria-hidden="true" viewBox="0 0 212 56" preserveAspectRatio="none" fill="none" stroke="#9ad5cb" stroke-width="1.25"><path d="M4 61c28-5 36-29 62-34s42 7 66-2 37-30 72-33m-189 70c27-6 36-26 62-31s42 6 65-3 35-27 69-31m-181 65c24-7 34-24 57-28s42 5 65-4 35-24 68-27"/></svg>
        <svg class="pe-bullhorn" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" stroke-linecap="round"><path d="M3.5 9.2v5.6h4.8l10.2 3.8V5.4L8.3 9.2zM7 14.8l1.6 5.1h3l-1.1-4.2M21 10v4"/></svg>
        <span class="pe-section">{{ copy.label }}</span>
        <button type="button" class="pe-close" :aria-label="copy.close" @click="finish()"><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="m6 6 12 12m0-12L6 18"/></svg></button>
      </header>
      <div class="pe-main">
        <h2 id="pe-title" ref="heading" tabindex="-1" autofocus>{{ copy.title }}</h2>
        <p id="pe-intro" class="pe-intro">{{ copy.intro }}</p>
        <div class="pe-time" id="pe-eta">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 7v5l3.5 2"/></svg>
          <div><strong>{{ copy.estimate }}</strong><p>{{ copy.note }}</p></div>
        </div>
      </div>
      <div class="pe-actions">
        <a class="pe-contact" :href="contactHref" target="_blank" rel="noopener noreferrer" @click="contact"><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M4 14v-2a8 8 0 0 1 16 0v4c0 3-1 4.5-4 4.5h-3"/><rect x="3.2" y="11" width="4.3" height="6.5" rx="1.7"/><rect x="16.5" y="11" width="4.3" height="6.5" rx="1.7"/></svg>{{ copy.contact }}</a>
        <button type="button" class="pe-continue" @click="finish()">{{ copy.browse }}</button>
      </div>
      <footer v-if="guideTitle !== null" class="pe-foot"><button class="pe-guide" type="button" @click="finish(true)"><span><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M3 5.5c3-1.1 6-.8 9 1.2 3-2 6-2.3 9-1.2v13c-3-1.1-6-.8-9 1.2-3-2-6-2.3-9-1.2zM12 6.7v13"/></svg>{{ copy.view }}{{ guideTitle || copy.guide }}</span><svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m9 6 6 6-6 6"/></svg></button></footer>
    </dialog>
  </Teleport>
</template>

<style scoped src="./wechatPaymentNotice.css"></style>
