interface PriceFields {
  price_amount?: unknown
  effective_price_amount?: unknown
  promotion_price_amount?: unknown
  price_unavailable?: boolean
}

interface StockFields {
  is_sold_out?: boolean
  stock_status?: string
}

export interface StorefrontPricing extends PriceFields, StockFields {
  price_amount: unknown
  timed_offer?: unknown
  skus?: Array<PriceFields & StockFields & { is_active?: boolean }>
}

export function stocked(row: StockFields): boolean {
  return row.is_sold_out === false &&
    ['in_stock', 'low_stock', 'unlimited'].includes(row.stock_status || '')
}

function parseAmount(value: unknown): number | null {
  if (typeof value !== 'number' && typeof value !== 'string') return null
  if (typeof value === 'string' && !/^\d+(\.\d+)?$/.test(value.trim())) return null
  const amount = Number(value)
  return Number.isFinite(amount) && amount >= 0 ? amount : null
}

function effectivePrice(row: PriceFields): number | null {
  if (row.price_unavailable) return null
  const base = parseAmount(row.price_amount)
  if (base === null) return null
  const effective = parseAmount(row.effective_price_amount)
  if (effective !== null && effective <= base) return effective
  const promotion = parseAmount(row.promotion_price_amount)
  return promotion !== null && promotion < base ? promotion : base
}

// The product quote is for the default SKU. Cards marked “起” need the
// cheapest available option, without reordering the options on the detail page.
export function storefrontPrice(product: StorefrontPricing): number | null {
  const fallback = effectivePrice(product)
  const skus = product.skus
  if (fallback === null || product.timed_offer || !Array.isArray(skus) || skus.length < 2)
    return fallback
  let minimum: number | null = null
  for (const sku of skus) {
    if (sku.is_active !== true || !stocked(sku)) continue
    const amount = effectivePrice(sku)
    if (amount !== null && (minimum === null || amount < minimum)) minimum = amount
  }
  return minimum ?? fallback
}
