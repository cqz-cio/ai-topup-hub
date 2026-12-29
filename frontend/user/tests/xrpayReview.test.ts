import test from 'node:test'
import assert from 'node:assert/strict'
import { xrpayFeeDetail, parseXRPayReview, stageXRPayReview, takeXRPayReview } from '../src/utils/xrpayReview.ts'

const review = {
  order_no: 'TEST-1', channel_id: 9, use_balance: false, amount: '32.00',
  token: '1700000000000.' + 'a'.repeat(43),
}

test('checkout passes a quote once and drops unrelated payment data', () => {
  stageXRPayReview({ ...review, qr_code: 'unused', pay_url: 'unused' }, 'TEST-1', true)
  assert.deepEqual(takeXRPayReview('TEST-1', true), review)
  assert.equal(takeXRPayReview('TEST-1', true), null)
})

test('a different order, identity or checkout clears an earlier quote', () => {
  stageXRPayReview(review, 'TEST-1', false)
  assert.equal(takeXRPayReview('TEST-2', false), null)
  assert.equal(takeXRPayReview('TEST-1', false), null)
  stageXRPayReview(review, 'TEST-1', true)
  assert.equal(takeXRPayReview('TEST-1', false), null)
  stageXRPayReview(review, 'TEST-1', true)
  stageXRPayReview(undefined, 'TEST-2', true)
  assert.equal(takeXRPayReview('TEST-1', true), null)
})

test('amounts, channel and quote token must be valid before showing a review', () => {
  for (const change of [
    { order_no: 'TEST-2' }, { amount: '32' }, { amount: '32.001' }, { amount: '0.00' },
    { amount: '-1.00' }, { amount: 32 }, { token: '' }, { token: review.token + '!' },
    { channel_id: 0 }, { channel_id: 1.2 }, { use_balance: 'false' },
  ]) assert.equal(parseXRPayReview({ ...review, ...change }, 'TEST-1', false), null)
  const mixed = { ...review, amount: '0.01', use_balance: true }
  assert.equal(parseXRPayReview(mixed, 'TEST-1', true), null)
  assert.deepEqual(parseXRPayReview(mixed, 'TEST-1', false), mixed)
})

test('fee detail is tied to the server total across checkout, review and QR resume', () => {
  const priced = { ...review, amount: '1006.00', base_amount: '1000.00', fee_amount: '6.00', fee_rate: '0.60' }
  stageXRPayReview(priced, 'TEST-1', true)
  assert.deepEqual(takeXRPayReview('TEST-1', true), priced)
  const display = { base: '1000.00', fee: '6.00', rate: '0.6' }
  assert.deepEqual(xrpayFeeDetail(priced.amount, priced), display)
  assert.deepEqual(xrpayFeeDetail('1006.00', { fee_policy: 'customer_surcharge', fee_amount: 6, fee_rate: '0.60' }), display)
  assert.equal(xrpayFeeDetail('1000.00', { ...priced, fee_policy: 'merchant_absorbed' }), null)
  for (const change of [{ amount: '1000.00' }, { base_amount: '999.99' }, { fee_amount: '6.001' },
    { fee_rate: undefined }, { fee_rate: '101.00' }, { fee_amount: '-1.00' }]) {
    assert.equal(parseXRPayReview({ ...priced, ...change }, 'TEST-1', true), null)
  }
})
