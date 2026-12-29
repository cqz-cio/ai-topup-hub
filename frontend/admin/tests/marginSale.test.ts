import { test } from 'node:test'
import assert from 'node:assert/strict'
import { beijingTime, cents, marginFraction, marginPreview, saleWindow, marginRate, marginFixed, saleSummary } from '../src/utils/marginSale.ts'
import type { AdminPromotion, AdminProduct } from '../src/api/types.ts'

test('profit shares truncate only the final price and preserve a cent', () => {
  assert.equal(marginFraction(100000, 10000, 50000), '4/9')
  assert.deepEqual(marginPreview(100000, 10000, 50000, 50000), { price: 27777, profit: 17777 })
  assert.deepEqual(marginPreview(100000, 10000, 50000, 28000), { price: 18000, profit: 8000 })
  assert.deepEqual(marginPreview(100000, 10000, 50000, 10001), { price: 10001, profit: 1 })
  assert.equal(marginPreview(100000, 10000, 10000, 28000), null)
  assert.equal(marginPreview(100000, 10000, 50000, 9999), null)
  assert.equal(cents('500.009'), 0)
  assert.equal(cents('277.77'), 27777)
})

test('the two modes retain exact margins and validate boundaries', () => {
  assert.equal(marginFraction(100000, 10000, cents('5'), marginRate), '50%')
  assert.equal(marginFraction(100000, 10000, cents('500'), marginFixed), '4/9')
  for (const [price, rateTotal, fixedTotal] of [[100000, 55000, 50000], [50000, 30000, 27777], [28000, 19000, 18000]]) {
    assert.equal(marginPreview(100000, 10000, 500, price, marginRate)?.price, rateTotal)
    assert.equal(marginPreview(100000, 10000, 50000, price, marginFixed)?.price, fixedTotal)
  }
  assert.equal(marginPreview(100001, 10000, 500, 50000, marginRate)?.price, 30000)
  assert.equal(marginPreview(100000, 10000, 725, 28001, marginRate)?.price, 23050)
  assert.equal(marginPreview(100000, 10000, 90000, 50000, marginFixed), null)
  assert.equal(marginPreview(100000, 10000, 1000, 50000, marginRate), null)
  assert.equal(marginPreview(100000, 0, 500, 50000, marginRate), null)
  assert.equal(marginPreview(100000, 10000, 500, 10000, marginRate), null)
  assert.equal(marginPreview(100000, 10000, 500, 10001, marginRate)?.price, 10001)
})

test('product list quotes the first active SKU including its converted cost', () => {
  const product = { skus: [{ id: 1, is_active: false, price_amount: 10 }, { id: 2, is_active: true, price_amount: 1100, cost_price_amount: 90 }], margin_costs: {2: '100.00'} } as unknown as AdminProduct
  const rules = [marginFixed, marginRate].map((type, index) => ({
    id: index + 1, type, value: index ? 5 : 500, is_active: true, scope_ref_id: 9, ends_at: '2026-12-18T10:00:00Z',
  } as AdminPromotion))
  for (const sale of rules) {
    assert.equal(saleWindow([sale], Date.parse('2026-12-18T09:00:00Z'))[9]?.type, sale.type)
    assert.deepEqual(saleSummary(product, sale), {retail: 110000, price: 60000})
  }
})

test('admin uses Beijing time, showing current then next active sale', () => {
  const start = Date.parse('2026-12-18T01:00:00Z')
  assert.equal(beijingTime(start), '2026-12-18T09:00')
  const rows = [0, 1].map(i => ({
    id: i + 1, type: 'margin_price', scope_ref_id: 8, is_active: true,
    starts_at: new Date(start + i * 60000).toISOString(),
    ends_at: new Date(start + (i + 1) * 60000).toISOString(),
  } as AdminPromotion)).reverse()
  assert.equal(saleWindow(rows, start)[8]?.id, 1)
  assert.equal(saleWindow(rows, start + 60000)[8]?.id, 2)
  assert.equal(saleWindow(rows, start + 120000)[8], undefined)
})
