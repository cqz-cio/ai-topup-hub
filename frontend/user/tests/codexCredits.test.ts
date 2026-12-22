import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { getCatalogGlassCover } from '../src/utils/catalogGlass.ts'
import { codexCreditPoints, exactCreditStock, splitCodexCredits } from '../src/utils/codexCredits.ts'
import { imageDimensions } from '../src/utils/imageDimensions.ts'

test('Philippines credit tiers share the credit section without including similarly named subscriptions', () => {
  const products = ['codex-1500-ph', 'qzweb-73', 'codex-150-ph', 'codex-750-ph', 'qzweb-75', 'qzweb-74', 'qzweb-76']
    .map(slug => ({ slug }))
  const { credits } = splitCodexCredits(products)
  assert.deepEqual(credits.map(codexCreditPoints), [150, 250, 500, 750, 1000, 1500, 2500])
  assert.equal(codexCreditPoints({ slug: 'renamed', slug_aliases: ['codex-750-ph'] }), 750)
  assert.equal(codexCreditPoints({ slug: 'codex-750-ph-subscription' }), undefined)
})

test('published credit covers resolve to the matching glass artwork without replacing custom uploads', () => {
  const base = '/uploads/catalog/ellaix-auto/'
  const covers = [
    [base + 'codex-150-ph-c93f738b2ac6.svg', '150'],
    [base + 'codex-750-ph-8dec7de3220e.svg', '750'],
    [base + 'codex-1500-ph-195d86015978.svg', '1,500'],
    ['/catalog-products/qzweb/codex-250-ph-20261016.svg', '250'],
  ] as const
  for (const [original, amount] of covers) {
    const cover = getCatalogGlassCover(original)
    assert.ok(cover, original)
    assert.equal(getCatalogGlassCover(original + '?v=1#preview'), cover)
    assert.deepEqual(imageDimensions(cover), { width: 960, height: 540 })
    const svg = readFileSync(new URL('../public' + cover, import.meta.url), 'utf8')
    assert.doesNotMatch(svg, /<rect\b[^>]*\bwidth="(?:960|100%)"/, 'credit covers must not have a solid backplate')
    assert.ok(svg.includes('>' + amount + '</text>'))
    assert.ok(svg.includes('>菲区</text>'))
  }
  assert.equal(getCatalogGlassCover(base + 'codex-150-ph-custom.svg'), '')
  assert.equal(getCatalogGlassCover('/uploads/manual/codex-750-ph-8dec7de3220e.svg'), '')
})

test('credit section preserves the filtered input, regular order and original array', () => {
  const input = [{ slug: 'qzweb-78' }, { slug: 'zxa-8' }, { slug: 'qzweb-73' }, { slug: 'qzweb-6' }]
  const original = [...input]
  const { credits, other } = splitCodexCredits(input)
  assert.deepEqual(credits.map(codexCreditPoints), [250, 25000])
  assert.deepEqual(other.map(p => p.slug), ['zxa-8', 'qzweb-6'])
  assert.deepEqual(input, original)
  assert.equal(codexCreditPoints({ slug: 'codex-subscription' }), undefined)
})

test('stock comes from the API and respects hidden inventory and sold-out zero', () => {
  assert.equal(exactCreditStock({ stock_display_mode: 'exact', auto_stock_available: 9999 }), 9999)
  assert.equal(exactCreditStock({ stock_display_mode: 'exact', auto_stock_available: 0 }), 0)
  assert.equal(exactCreditStock({ stock_display_mode: 'exact', stock_quantity_hidden: true, auto_stock_available: 1 }), undefined)
  assert.equal(exactCreditStock({ stock_display_mode: 'hidden', auto_stock_available: 1 }), undefined)
  assert.equal(exactCreditStock({ stock_display_mode: 'exact', auto_stock_available: -1 }), undefined)
})
