import { resolveCatalogSkuPrice } from './memberPricing.ts'
import { amountToCents, centsToAmount } from './money.ts'

interface GeminiSku {
  id: number | string
  spec_values?: Record<string, string>
  stock_status?: string
  timed_offer?: unknown
  price_unavailable?: boolean
}

interface GeminiProduct {
  slug?: string
  fulfillment_type?: string
  wholesale_prices?: unknown[]
  timed_offer?: unknown
}

// Use the same server prices and SKU identifiers as the cart. If the catalog
// changes shape, keep the complete standard picker instead of hiding new rows.
export function geminiAccountOptions(
  product: GeminiProduct | null, skus: GeminiSku[], locale: string, currency: string,
) {
  if (product?.slug !== 'gemini-pro-account' || product.fulfillment_type !== 'manual'
    || locale !== 'zh-CN' || currency !== 'CNY' || !skus.length || product.wholesale_prices?.length
    || product.timed_offer) return null

  const options = []
  for (const sku of skus) {
    const label = sku.spec_values?.['规格'] || ''
    const match = /^(美国|随机)地区实付成品号（(仅限网页版，)?质保(首登|\d+天)(，带RT)?）$/.exec(label)
    const amount = resolveCatalogSkuPrice(product, sku)
    if (!match?.[3] || !amount || sku.timed_offer || sku.price_unavailable || (match[2] && match[4])) return null
    const [, region, web, term = '', rt] = match
    const warranty = term === '首登' ? '质保首登' : '质保 ' + term.replace('天', ' 天')
    const detail = warranty + (rt ? ' · 带 RT' : '')
    const edition = region + '地区' + (web ? ' · 仅限网页版' : '')
    const compact = region + (web ? ' · 仅网页版' : '') + ' · ' + detail.replace(/ /g, '')
    // Desktop pairs US and random regions. On mobile keep the catalog order.
    const order = web ? 6 : (rt ? 4 : term === '首登' ? 0 : 2) + (region === '美国' ? 0 : 1)
    options.push({ id: Number(sku.id), sku, label, edition, detail, compact, amount, order, web: !!web })
  }
  return options
}

export function geminiAccountTotal(unit: string | undefined, quantity: number) {
  const cents = amountToCents(unit)
  if (cents === null || !Number.isSafeInteger(quantity) || quantity < 1 || !Number.isSafeInteger(cents * quantity)) return null
  return centsToAmount(cents * quantity)
}
