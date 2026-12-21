import test from 'node:test'
import assert from 'node:assert/strict'
import { pro100, pro100Products } from '../src/utils/pro100.ts'
import { appendRechargeLinks, resolveRechargeGuide, rechargeHtml } from '../src/utils/gptRecharge.ts'

const category = 'gpt-recharge'
const stocked = { is_sold_out: false, stock_status: 'in_stock' }
const row = {
  ...stocked, id: 7, slug: 'opaque-supplier-name', category: { slug: category },
  title: { 'zh-CN': 'ChatGPT Pro 100 美元（iOS 美区）' }, fulfillment_type: 'auto', price_amount: '680',
}
const other = { ...row, slug: 'new-region', id: 8, title: 'ChatGPT Pro 100美金 兑换码｜瑞典｜自动发码' }

test('matches active automatic options by tier and category, even after a region or category rename', () => {
  const filtered = pro100Products([
    row, other, { ...row, is_active: false }, { ...row, price_unavailable: true },
    { ...row, fulfillment_type: 'manual' }, { ...row, category: { slug: 'gpt-ready-accounts' } },
    { ...row, stock_status: 'unknown' }, { ...row, is_sold_out: true }, { ...row, price_amount: 'invalid' },
    ...['ChatGPT Plus 100 美金','ChatGPT Pro 1000 美元','ChatGPT Pro 100美金成品号','ChatGPT Pro 100 美元续费绑卡',
      'Claude Pro 100 USD','ChatGPT Pro 200 美金','ChatGPT Pro 100/500'].map(title => ({ ...row, title })),
  ], category)
  assert.deepEqual(filtered, [row, other])
  assert.deepEqual(pro100Products([row], ''), [])
  const future = { ...row, slug: 'another-supplier', category: { slug: 'new-gpt' }, title: 'GPT Pro 100 USD｜新地区' }
  assert.deepEqual(pro100Products([row, future], 'new-gpt'), [future])
})

test('stable numeric ordering tracks the current effective quote and purchasable options without mutation', () => {
  const sku = { ...stocked, is_active: true, price_amount: '900' }
  const promo = { ...other, price_amount: '1200', effective_price_amount: '659.50' }
  const many = { ...other, slug: 'multiple', price_amount: '900', skus: [sku,
    { ...sku, is_sold_out: true, price_amount: '2' }, { ...sku, is_active: false, price_amount: '3' },
    { ...sku, effective_price_amount: '666' }] }
  const original = [row, many, promo]
  assert.deepEqual(pro100Products(original, category), [promo, many, row])
  assert.deepEqual(original, [row, many, promo])
  assert.deepEqual(pro100Products([{ ...row, skus: [{ ...sku, is_active: false }] },
    { ...row, skus: [{ ...sku, price_unavailable: true }] }], category), [])
  assert.deepEqual(pro100Products([], category), [])
})

test('fixed URL has a single link in the main recharge guide and is not a product alias', () => {
  const guide = resolveRechargeGuide({ '/categories/gpt-recharge': '/categories/gpt-recharge' })
  assert.equal(pro100.path, '/products/chatgpt-pro-100')
  assert.equal(rechargeHtml(guide).split('href="' + pro100.path + '"').length, 2)
  assert.ok(!(pro100.path in guide.catalogIdentities))
})

test('comparison link only appears once in relevant navigation, keeping the specific SKU link', () => {
  const links = { '/categories/gpt-recharge': '/categories/gpt-recharge' }
  const fixed = 'href="' + pro100.path + '"'
  const html = '<a href="/products/chatgpt-pro-100-ph">菲区</a>'
  const related = (source: string) => appendRechargeLinks(source, 'article', 'chatgpt-code-region-check', '', false, links)
  assert.equal(related(related(html)).split(fixed).length, 2)
  assert.ok(related(html).includes(html))
  assert.ok(appendRechargeLinks('', 'product', row.slug, category, false, links, row).includes(fixed))
  assert.ok(!appendRechargeLinks('', 'product', row.slug, category, true, links, row).includes(fixed))
  assert.ok(!appendRechargeLinks('', 'product', 'plus', category, false, links, { ...row, title: 'ChatGPT Plus' }).includes(fixed))
})
