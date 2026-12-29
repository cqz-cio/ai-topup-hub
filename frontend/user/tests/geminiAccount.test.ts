import { test } from 'node:test'
import assert from 'node:assert/strict'
import { geminiAccountOptions, geminiAccountTotal } from '../src/utils/geminiAccount.ts'

const product = { slug: 'gemini-pro-account', fulfillment_type: 'manual' }
const labels = [
  '美国地区实付成品号（质保首登）', '随机地区实付成品号（质保首登）',
  '随机地区实付成品号（仅限网页版，质保首登）', '随机地区实付成品号（质保25天）',
  '美国地区实付成品号（质保20天）', '随机地区实付成品号（质保25天，带RT）',
  '美国地区实付成品号（质保20天，带RT）',
]
const skus = labels.map((label, i) => ({
  id: 128 + i, spec_values: { 规格: label }, price_amount: [88, 82.6, 27.6, 108, 115, 125, 125][i],
}))
test('Gemini retains the original mobile order and pairs comparable terms on desktop', () => {
  const rows = geminiAccountOptions(product, skus, 'zh-CN', 'CNY')!
  assert.deepEqual(rows.map(s => s.label), labels)
  assert.deepEqual([...rows].sort((a, b) => a.order - b.order).map(s => s.id), [128, 129, 132, 131, 134, 133, 130])
  assert.equal(rows[2].edition, '随机地区 · 仅限网页版')
  assert.equal(rows[2].detail, '质保首登')
  assert.equal(rows[6].detail, '质保 20 天 · 带 RT')
  assert.equal(rows[5].compact, '随机 · 质保25天·带RT')
})
test('Gemini uses current effective prices and integer cents for line totals', () => {
  const changed = [{ ...skus[1], effective_price_amount: '70.13' }]
  const row = geminiAccountOptions(product, changed, 'zh-CN', 'CNY')![0]
  assert.equal(row.amount, '70.13')
  assert.equal(geminiAccountTotal(row.amount, 3), '210.39')
  assert.equal(geminiAccountTotal('82.60', 3), '247.80')
  assert.equal(geminiAccountTotal(undefined, 1), null)
  assert.equal(geminiAccountTotal('88', 0), null)
})
test('Other products, regions, unsupported conditions and future formats keep standard controls', () => {
  for (const p of [{...product, slug: 'other'}, {...product, fulfillment_type: 'auto'}, {...product, wholesale_prices: [{}]}]) {
    assert.equal(geminiAccountOptions(p, skus, 'zh-CN', 'CNY'), null)
  }
  assert.equal(geminiAccountOptions(product, skus, 'zh-CN', 'USD'), null)
  assert.equal(geminiAccountOptions(product, skus, 'en-US', 'CNY'), null)
  assert.equal(geminiAccountOptions(product, [...skus, { id: 99 }], 'zh-CN', 'CNY'), null)
  assert.equal(geminiAccountOptions(product, [{ ...skus[0], timed_offer: {} }], 'zh-CN', 'CNY'), null)
})
