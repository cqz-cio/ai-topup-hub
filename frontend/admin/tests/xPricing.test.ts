import { effectiveX } from '../src/views/admin/components/effectiveX.ts'
import test from 'node:test'
import assert from 'node:assert/strict'
import { xAmount, xChanges, xEditorRows } from '../src/utils/xPricing.ts'

test('X price patches preserve untouched cells and require explicit positive CNY amounts', () => {
  for (const value of ['-1','0','0.0001','10000000000','4.120','1e2','NaN']) assert.equal(xAmount(value),null)
  const cell = { product_id: 2, sku_id: 0, before: '100.50', value: '100.5' }
  assert.deepEqual(xChanges([cell]), [])
  assert.deepEqual(xChanges([cell, { ...cell, sku_id: 9, value: '' }]), [
    { product_id: 2, sku_id: 9, before: '100.50', after: '' },
  ])
  assert.throws(() => xChanges([{ ...cell, value:'0' }]))
  assert.equal(xChanges([{ ...cell, value:'149' }])[0]?.after, '149.00')
})

const price = (sku_id: number, before = '') => ({ product_id: 2, sku_id, before, value: before })

test('one active SKU inherits the product field without creating a SKU price', () => {
  for (const saved of ['', '36.84']) {
    const rows = [price(0, saved), price(150)]
    const inputs = xEditorRows(rows)
    assert.equal(inputs.length, 1)
    assert.equal(inputs[0], rows[0])
    assert.deepEqual(xChanges(rows), [])
    inputs[0]!.value = '40'
    assert.deepEqual(xChanges(rows), [{ product_id: 2, sku_id: 0, before: saved, after: '40.00' }])
  }
})

test('a single saved SKU price is shown and edited without rewriting the default', () => {
  for (const saved of ['', '39.84', '36.84']) {
    const rows = [price(0, saved), price(150, '36.84')]
    const [visible] = xEditorRows(rows)
    assert.equal(visible, rows[1])
    assert.equal(visible!.value, '36.84')
    assert.deepEqual(xChanges(rows), [])
    visible!.value = ''
    assert.equal(xEditorRows(rows)[0], visible)
    assert.deepEqual(xChanges(rows), [{ product_id: 2, sku_id: 150, before: '36.84', after: '' }])
    visible!.before = ''
    assert.equal(xEditorRows(rows)[0], rows[0])
    assert.equal(rows[0]!.value, saved)
  }
})

test('multiple active SKUs keep their rows, other edits do not touch single SKU prices', () => {
  const single = [price(0, '39.84'), price(150, '36.84')]
  const multi = [price(0, '59.00'), price(250), price(500, '80.00')]
  assert.equal(xEditorRows(multi), multi)
  xEditorRows(multi)[2]!.value = '85'
  assert.deepEqual(xChanges([...single, ...multi]), [{ product_id: 2, sku_id: 500, before: '80.00', after: '85.00' }])
})

test('member detail shows active X overrides or defaults and never substitutes retail', () => {
  const products = [{
    id: 1, is_active: true, title: {}, slug: 'test', category_id: 9,
    category: { id: 9, is_active: true },
    skus: [11, 12, 13].map(id => ({ id, product_id: 1, is_active: id !== 13, price_amount: '50.00' })),
  }] as unknown as Parameters<typeof effectiveX>[0]
  const base = { product_id: 1, sku_id: 0, price_amount: '30.00' }
  const sku = { product_id: 1, sku_id: 11, price_amount: '28.00' }
  const title = () => 'Example'
  const rows = effectiveX(products, [base, sku], title)
  assert.deepEqual(rows.map(row => [row.special, row.effective]), [[true, '¥28.00'], [false, '¥30.00']])
  assert.equal(effectiveX(products, [sku], title)[1]?.effective, null)
  assert.throws(() => effectiveX(products, [sku, sku], title))
  assert.throws(() => effectiveX(products, [{ ...sku, price_amount: 0 }], title))
  products[0]!.category!.is_active = false
  assert.deepEqual(effectiveX(products, [base], title), [])
})
