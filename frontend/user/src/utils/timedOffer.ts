import { amountToCents, centsToAmount } from './money.ts'

export interface DisplayWindow {
  server_time: string
  ends_at: string
}

export interface TimedOffer extends DisplayWindow {
  id: number
  regular: string | number
  audience: 'public' | 'member' | 'personal'
}

// A single deadline per response, independent of the customer's time zone
// and device clock offset. Never restart a countdown when a card remounts.
const deadlines = new WeakMap<DisplayWindow, number>()
export function offerDeadline(offer: DisplayWindow, now = Date.now()) {
  const remembered = deadlines.get(offer)
  if (remembered !== undefined) return remembered
  const remaining = Date.parse(offer.ends_at) - Date.parse(offer.server_time)
  const deadline = Number.isFinite(remaining) ? now + Math.max(0, remaining) : 0
  deadlines.set(offer, deadline)
  return deadline
}

export function saleMoney(value: unknown, currency = 'CNY', fixed = false) {
  const cents = amountToCents(value)
  if (cents === null) return '—'
  const number = centsToAmount(cents)
  return (currency === 'CNY' ? '¥' : currency + ' ') + (fixed ? number : number.replace(/\.00$/, ''))
}

export function saleSaving(regular: unknown, sale: unknown, currency = 'CNY') {
  const before = amountToCents(regular)
  const after = amountToCents(sale)
  return before !== null && after !== null && before > after
    ? saleMoney(centsToAmount(before - after), currency) : ''
}

export function timeLeft(deadline: number, now: number) {
  const seconds = Math.max(0, Math.ceil((deadline - now) / 1000))
  return {
    days: Math.floor(seconds / 86400),
    parts: [Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60, seconds % 60].map(part => String(part).padStart(2, '0')),
  }
}

export function cartOfferPrice(item: { offerUntil?: number; promotionPriceAmount?: string; pricingUserId?: number }, viewer: number, now = Date.now()) {
  return item.offerUntil && item.offerUntil > now && item.pricingUserId === viewer
    ? amountToCents(item.promotionPriceAmount) : null
}
