import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { geminiUltraChoices } from '../../docs/catalog/gemini-ultra-account/picker.mjs'

const catalog = JSON.parse(readFileSync(new URL('../../docs/catalog/gemini-ultra-account/product.json', import.meta.url)))
const product = { slug: catalog.slug, fulfillment_type: 'manual' }
const variants = catalog.skus.map(({ label, price, code }, index) => ({
  id: 500 + index, price_amount: price, spec_values: { 规格: label }, sku_code: code,
}))
const price = (product, sku) => sku.price_amount
const choices = (item = product, skus = variants, resolve = price) =>
  geminiUltraChoices(item, skus, 'zh-CN', 'CNY', resolve)

test('one radio per SKU, in approved order, with the same identifiers for checkout', () => {
  const rows = choices()
  assert.deepEqual(rows.map(r => r.amount), ['387.00', '508.00', '147.00', '259.00'])
  assert.deepEqual(rows.map(r => r.id), [500, 501, 502, 503])
  assert.deepEqual(rows.map(r => r.order), [0, 1, 2, 3])
  assert.deepEqual(rows.map(r => r.sku), variants)
  assert.ok(rows.every(r => !r.web && r.label && r.compact))
  assert.match(rows[1].compact, /RT/)
  assert.ok(rows.slice(2).every(r => r.compact.includes('仅限网页版')))
})

test('member prices are resolved at render time, even if variants change order', () => {
  const rows = choices(product, variants.slice().reverse(), (_, sku) => sku.id === 503 ? '235.00' : sku.price_amount)
  assert.equal(rows[0].amount, '235.00')
  assert.equal(rows[0].edition, '20× 仅限网页版')
  assert.equal(rows[0].id, 503)
})

test('unrecognized offers, other locales, Pro and hidden prices use the original UI', () => {
  for (const patch of [{ slug: 'gemini-pro-account' }, { timed_offer: {} }, { wholesale_prices: [{}] },
    { fulfillment_type: 'auto' }]) assert.equal(choices({ ...product, ...patch }), null)
  for (const patch of [{ price_unavailable: true }, { timed_offer: {} }, { spec_values: { 规格: '其他' } }]) {
    assert.equal(choices(product, [variants[0], { ...variants[1], ...patch }]), null)
  }
  assert.equal(choices(product, [], price), null)
  assert.equal(choices(product, variants, () => null), null)
  assert.equal(geminiUltraChoices(product, variants, 'en-US', 'CNY', price), null)
  assert.equal(geminiUltraChoices(product, variants, 'zh-CN', 'USD', price), null)
})
