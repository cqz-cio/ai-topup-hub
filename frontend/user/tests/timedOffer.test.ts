import { test } from 'node:test'
import assert from 'node:assert/strict'
import { offerDeadline, timeLeft, saleSaving, cartOfferPrice, type TimedOffer } from '../src/utils/timedOffer.ts'
import { resolveCartPricingSnapshot } from '../src/utils/cartPricingSnapshot.ts'

test('sale clock respects server time, rounds up, and never restarts on remount', () => {
  const offer: TimedOffer = {id: 1, regular: '500', audience: 'member', server_time: '2026-12-18T09:00:00+08:00', ends_at: '2026-12-18T01:01:00Z'}
  assert.equal(offerDeadline(offer, 200), 60200)
  assert.equal(offerDeadline(offer, 600), 60200)
  assert.deepEqual(timeLeft(60200, 60199), {days: 0, parts: ['00', '00', '01']})
  assert.deepEqual(timeLeft(60200, 60200), {days: 0, parts: ['00', '00', '00']})
  assert.deepEqual(timeLeft(90061000, 0), {days: 1, parts: ['01', '01', '01']})
  assert.equal(saleSaving('500.00','277.77'), '¥222.23')
})
test('an unsafe quote clears the cached discount until the SKU is safe again', () => {
  const unsafe = resolveCartPricingSnapshot({}, { price_amount: '500', price_unavailable: true, promotion_price_amount: '277.77' }, 42)
  assert.equal(unsafe.priceUnavailable, true)
  assert.equal(unsafe.promotionPriceAmount, undefined)
  assert.equal(unsafe.displayPriceAmount, undefined)
  assert.equal(unsafe.offerUntil, undefined)
  const restored = resolveCartPricingSnapshot({}, { price_amount: '500', effective_price_amount: '300.00' }, 42)
  assert.equal(restored.priceUnavailable, false)
  assert.equal(restored.displayPriceAmount, '300.00')
})

test('personal offer expires without changing the permanent price or leaking to a different account', () => {
  const sku = {id: 10, price_amount: '280', retail_price_amount: '1000', user_price_amount: '280',
    effective_price_amount: '180.00', promotion_price_amount: '180.00',
    timed_offer: {id: 2, regular: '280', audience: 'personal', server_time: '2026-12-18T09:00Z', ends_at: '2026-12-18T10:00Z'}}
  const item = resolveCartPricingSnapshot({}, sku, 42)
  assert.equal(item.priceAmount, '1000.00')
  assert.equal(item.userPriceAmount, '280')
  assert.equal(item.displayPriceAmount, '180.00')
  assert.equal(cartOfferPrice(item, 42, item.offerUntil! - 1), 18000)
  assert.equal(cartOfferPrice(item, 42, item.offerUntil!), null)
  assert.equal(cartOfferPrice(item, 43), null)
  assert.equal(cartOfferPrice(item, 0), null)
})
