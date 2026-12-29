import { amountToCents, centsToAmount } from './money.ts'

// Only pass the server quote across the SPA navigation. Never put the
// confirmation proof in a query string, history state or persistent storage.
export interface XRPayReview {
  order_no: string
  channel_id: number
  use_balance: boolean
  amount: string
  base_amount?: string
  fee_amount?: string
  fee_rate?: string
  token: string
}

type AmountDetail = { xrpay_step?: number; base_amount?: unknown; fee_amount?: unknown; fee_rate?: unknown; fee_policy?: string }

// Use the server's quote or the saved payment. A new channel rate must never
// change the fee shown for an existing QR code.
export function xrpayFeeDetail(amount: string, data?: AmountDetail | null) {
  if (!data || (data.fee_policy !== undefined && data.fee_policy !== 'customer_surcharge')) return null
  if (!/^\d+(?:\.\d{1,2})?$/.test(String(data.fee_rate)) ||
      !/^\d+(?:\.\d{1,2})?$/.test(String(data.fee_amount))) return null
  const gross = amountToCents(amount)
  const fee = amountToCents(data.fee_amount)
  const rate = Number(data.fee_rate)
  if (gross === null || fee === null || gross <= fee || rate < 0 || rate > 100) return null
  const base = centsToAmount(gross - fee)
  if (data.base_amount !== undefined && data.base_amount !== base) return null
  return { base, fee: centsToAmount(fee), rate: String(rate) }
}

export function parseXRPayReview(value: unknown, orderNo: string, guest: boolean): XRPayReview | null {
  if (!value || typeof value !== 'object' || !orderNo) return null
  const q = value as Partial<XRPayReview>
  if (q.order_no !== orderNo || typeof q.channel_id !== 'number' ||
      !Number.isSafeInteger(q.channel_id) || q.channel_id <= 0 ||
      typeof q.use_balance !== 'boolean' || (guest && q.use_balance) ||
      typeof q.amount !== 'string' || !/^(?:0|[1-9]\d*)\.\d{2}$/.test(q.amount) || q.amount === '0.00' ||
      typeof q.token !== 'string' || !/^\d{10,16}\.[\w-]{43}$/.test(q.token)) return null
  const review = { order_no: orderNo, channel_id: q.channel_id, use_balance: q.use_balance, amount: q.amount, token: q.token }
  if (q.base_amount === undefined && q.fee_amount === undefined && q.fee_rate === undefined) return review
  if (![q.base_amount, q.fee_amount, q.fee_rate].every(v => typeof v === 'string' && /^\d+\.\d{2}$/.test(v)) ||
      !xrpayFeeDetail(q.amount, q)) return null
  return { ...review, base_amount: q.base_amount, fee_amount: q.fee_amount, fee_rate: q.fee_rate }
}

let pending: { guest: boolean; review: XRPayReview } | null = null
export function stageXRPayReview(data: unknown, orderNo: string, guest: boolean) {
  const review = parseXRPayReview(data, orderNo, guest)
  pending = review ? { guest, review } : null
}
export function takeXRPayReview(orderNo: string, guest: boolean) {
  const staged = pending
  pending = null
  return staged?.guest === guest && staged.review.order_no === orderNo ? staged.review : null
}
