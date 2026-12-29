import test from 'node:test'
import assert from 'node:assert/strict'
import { eligibleForRenewal, xrCountdown, xrAdjustment, rememberXRWait, resumeXRWait } from '../src/utils/xrpayConcurrency.ts'

test('XRPay renewal uses the last minute and cannot outrun the order or count cap', () => {
  const now = Date.parse('2026-12-16T08:00:00Z')
  const payment = { xrpay_flex: true, xrpay_restart: 17, expires_at: new Date(now + 60000).toISOString() }
  const order = { status: 'pending_payment', expires_at: new Date(now + 120000).toISOString() }
  assert.equal(eligibleForRenewal(payment, order, now), true)
  for (const time of [now - 1, now + 60000]) assert.equal(eligibleForRenewal(payment, order, time), false)
  assert.equal(eligibleForRenewal({ ...payment, xrpay_restart: 18 }, order, now), false)
  assert.equal(eligibleForRenewal({ ...payment, xrpay_flex: false }, order, now), false)
  assert.equal(eligibleForRenewal({ ...payment, fee_policy: 'none' }, order, now), false)
  assert.equal(eligibleForRenewal({ ...payment, fee_policy: 'customer_surcharge' }, order, now), true)
  assert.equal(eligibleForRenewal(payment, { ...order, expires_at: payment.expires_at }, now), false)
  assert.equal(eligibleForRenewal(payment, { ...order, status: 'paid' }, now), false)
})

test('XRPay queue clock rounds up and never goes negative', () => {
  assert.equal(xrCountdown(undefined, 0), '')
  assert.equal(xrCountdown('not a date', 0), '')
  assert.equal(xrCountdown(new Date(60001).toISOString(), 0), '01:01')
  assert.equal(xrCountdown(new Date(60001).toISOString(), 61000), '00:00')
})

test('XRPay standard fee is reconstructed from the actual discounted or restarted payment', () => {
  assert.deepEqual(xrAdjustment({ fee_amount: '0.55', xrpay_step: -5 }), { original: '0.60', change: '0.05', discount: true })
  assert.deepEqual(xrAdjustment({ fee_amount: '0.70', xrpay_step: 10 }), { original: '0.60', change: '0.10', discount: false })
  assert.deepEqual(xrAdjustment({ fee_amount: '0.00', xrpay_step: -1 }), { original: '0.01', change: '0.01', discount: true })
  for (const step of [-6, 0, 1.25, 11]) assert.equal(xrAdjustment({ fee_amount: '0.60', xrpay_step: step }), null)
})

test('XRPay reload only persists the channel, balance flag and time, scoped to guest or member', () => {
  const map = new Map<string, string>()
  Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, value: {
    setItem: (k: string, v: string) => map.set(k, v), getItem: (k: string) => map.get(k),
    removeItem: (k: string) => map.delete(k),
  } })
  try {
    const state = { state: 'ready' as const, amount: '10.59', token: 'secret', channel_id: 42, use_balance: false }
    rememberXRWait('one', true, state)
    assert.equal(resumeXRWait('one', false), null)
    assert.equal(resumeXRWait('two', true), null)
    assert.deepEqual(resumeXRWait('one', true), state)
    assert.deepEqual(resumeXRWait('one', true), { state: 'waiting', channel_id: 42, use_balance: false })
    assert.doesNotMatch([...map.values()].join(), /secret|10[.]59/)
    rememberXRWait('one', true)
    assert.equal(resumeXRWait('one', true), null)
  } finally {
    Reflect.deleteProperty(globalThis, 'sessionStorage')
  }
})
