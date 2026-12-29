import { computed, onUnmounted, ref, watch } from 'vue'
import { offerDeadline, type DisplayWindow, type TimedOffer } from '../utils/timedOffer'

// Cards in templates without a page-wide refresh can retain an old response.
export function useLiveOffer(getOffer: () => TimedOffer | undefined) {
  return useLiveWindow(getOffer)
}

export function useLiveWindow<T extends DisplayWindow>(getOffer: () => T | undefined) {
  const clock = ref(Date.now())
  useOfferExpiry(() => {
    const offer = getOffer()
    return [offer && offerDeadline(offer)]
  }, () => { clock.value = Date.now() })
  return computed(() => {
    const offer = getOffer()
    return offer && offerDeadline(offer) > Math.max(clock.value, Date.now()) ? offer : undefined
  })
}

// One timer for the nearest deadline on a page. The normal refresh on focus
// and the periodic stock refresh still run for new or manually ended sales.
export function useOfferExpiry(deadlines: () => (number | undefined)[], expire: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined
  const clear = () => { if (timer !== undefined) clearTimeout(timer) }
  const schedule = () => {
    clear()
    const now = Date.now()
    const next = Math.min(...deadlines().filter((value): value is number => !!value && value > now))
    if (!Number.isFinite(next)) return
    timer = setTimeout(() => {
      if (Date.now() >= next) expire()
      schedule()
    }, Math.min(next - now + 10, 2_147_000_000))
  }
  watch(deadlines, schedule, { immediate: true })
  onUnmounted(clear)
}
