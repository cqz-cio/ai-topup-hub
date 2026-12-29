<template>
  <div ref="body" class="prose prose-lg max-w-none theme-prose gg-body" @click="openImage" v-html="html" />
  <Teleport to="body">
    <dialog ref="modal" class="gg-viewer" aria-labelledby="gg-caption"
      @click.self="close" @close="reset">
      <div class="gg-window">
        <div class="gg-tools">
          <span id="gg-caption">{{ caption }}</span>
          <button type="button" :aria-label="zoomed ? '适应屏幕' : '继续放大'" @click="toggleZoom">
            <component :is="zoomed ? ZoomOut : ZoomIn" :size="21" />
          </button>
          <button type="button" aria-label="关闭大图" autofocus @click="close"><X :size="22" /></button>
        </div>
        <div ref="canvas" class="gg-canvas" :class="{ 'gg-zoomed': zoomed }">
          <img v-if="image" :alt="caption" :src="image" @click="toggleZoom" />
        </div>
      </div>
    </dialog>
  </Teleport>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { X, ZoomIn, ZoomOut } from 'lucide-vue-next'
import { currentSection, isStepImage } from './illustratedGuide'
import './illustratedGuide.css'

const props = defineProps<{ html: string }>()
const body = ref<HTMLElement>()
const modal = ref<HTMLDialogElement>()
const canvas = ref<HTMLElement>()
const image = ref('')
const caption = ref('')
const zoomed = ref(false)
let opener: HTMLAnchorElement | undefined

function close() {
  modal.value?.close()
}
function reset() {
  zoomed.value = false
  image.value = ''
  if (opener?.isConnected) opener.focus({ preventScroll: true })
  opener = undefined
}
function toggleZoom() {
  zoomed.value = !zoomed.value
  nextTick(() => {
    const el = canvas.value
    if (el) el.scrollTo((el.scrollWidth - el.clientWidth) / 2, (el.scrollHeight - el.clientHeight) / 2)
  })
}
function openImage(event: MouseEvent) {
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.button !== 0) return
  const a = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a.gg-image') : null
  const img = a?.querySelector('img')
  if (!a || !img || !modal.value?.showModal || !isStepImage(a.getAttribute('href'), img.getAttribute('src'))) return
  event.preventDefault()
  opener = a
  caption.value = img.alt
  image.value = img.src
  modal.value.showModal()
}

watch([body, () => props.html], ([el], _old, cleanup) => {
  if (!el) return
  close()
  const headings = Array.from(el.querySelectorAll<HTMLElement>('h2[id]'))
  const links = Array.from(el.querySelectorAll<HTMLAnchorElement>('.gg-nav a'))
  const requested = headings.find(h => '#' + h.id === window.location.hash)
  if (requested) requested.scrollIntoView({ block: 'start', behavior: 'instant' })
  let frame = 0
  let selected = ''
  const sync = () => {
    frame = 0
    const tops = headings.map(h => h.getBoundingClientRect().top)
    const key = headings[currentSection(tops, 112)]?.id
    if (!key || selected === key) return
    selected = key
    for (const a of links) {
      if (a.hash === '#' + key) a.setAttribute('aria-current', 'location')
      else a.removeAttribute('aria-current')
    }
  }
  const schedule = () => { if (!frame) frame = requestAnimationFrame(sync) }
  window.addEventListener('scroll', schedule, { passive: true })
  window.addEventListener('resize', schedule)
  schedule()
  cleanup(() => {
    cancelAnimationFrame(frame)
    window.removeEventListener('scroll', schedule)
    window.removeEventListener('resize', schedule)
  })
}, { flush: 'post' })
onBeforeUnmount(close)
</script>
