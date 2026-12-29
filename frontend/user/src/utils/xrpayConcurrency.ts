import { amountToCents, centsToAmount } from './money.ts'

export type XRAction = 'poll' | 'accept' | 'leave' | 'quote' | 'renew'
export interface XRState {
  state: 'waiting' | 'ready' | 'left' | 'processing' | 'limited' | 'cooldown' |
    'other_queue' | 'changed' | 'restart_busy' | 'quote' | 'check'
  channel_id: number
  use_balance: boolean
  until?: string
  payment_id?: number
  amount?: string
  token?: string
  step?: number
  position?: number
}

export function eligibleForRenewal(payment: any, order: any, now: number) {
  const end = Date.parse(payment?.expires_at)
  return payment?.xrpay_flex === true && payment.fee_policy !== 'none' && order?.status === 'pending_payment' &&
    Number(payment.xrpay_restart || 0) < 18 && end > now && end - now <= 60_000 &&
    (!order.expires_at || Date.parse(order.expires_at) > end)
}

export function xrCountdown(until: string | undefined, now: number) {
  if (!until || !Number.isFinite(Date.parse(until))) return ''
  const left = Math.max(0, Math.ceil((Date.parse(until) - now) / 1000))
  return [Math.floor(left / 60), left % 60].map(v => String(v).padStart(2, '0')).join(':')
}

export function xrAdjustment(payment?: { xrpay_step?: number; fee_amount?: unknown } | null) {
  const step = Number(payment?.xrpay_step)
  const total = amountToCents(payment?.fee_amount)
  if (total == null || !Number.isInteger(step) || !step || step < -5 || step > 10 || total < step) return null
  return { original: centsToAmount(total - step), change: centsToAmount(Math.abs(step)), discount: step < 0 }
}

// Persist only a hint to resume a server-side queue, never a QR, amount or
// credential. A refresh still requires the normal member/guest authorization.
let staged: { key: string; value: XRState } | null = null
const keyFor = (order: string, guest: boolean) => 'xr-wait-' + (guest ? 'g-' : 'm-') + order
export function rememberXRWait(order: string, guest: boolean, value?: XRState | null) {
  if (!order) return
  const key = keyFor(order, guest)
  staged = value && value.state !== 'quote' ? { key, value } : null
  try {
    if (value && ['waiting', 'ready', 'processing'].includes(value.state)) {
      sessionStorage.setItem(key, JSON.stringify([value.channel_id, value.use_balance, Date.now()]))
    } else sessionStorage.removeItem(key)
  } catch { /* tab storage is optional */ }
}

export function resumeXRWait(order: string, guest: boolean): XRState | null {
  const key = keyFor(order, guest)
  if (staged?.key === key) {
    const { value } = staged
    staged = null
    return value
  }
  try {
    const [id, wallet, time] = JSON.parse(sessionStorage.getItem(key) || '[]')
    if (Number.isSafeInteger(id) && id > 0 && typeof wallet === 'boolean' && !(guest && wallet) &&
        Number.isFinite(time) && Date.now() - time < 60_000) {
      return { state: 'waiting', channel_id: id, use_balance: wallet }
    }
    sessionStorage.removeItem(key)
  } catch { /* storage unavailable */ }
  return null
}
