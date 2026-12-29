import type { AdminProduct, AdminPromotion } from '../api/types.ts'

export const legacyPrice = 'margin_price'
export const marginRate = 'margin_rate'
export const marginFixed = 'margin_fixed'
export type SaleMode = typeof marginRate | typeof marginFixed

export function isMarginType(kind: string) {
  return kind === marginRate || kind === marginFixed || kind === legacyPrice
}

export function cents(value: unknown): number {
  const parts = /^(\d{1,10})(?:\.(\d{1,2}))?$/.exec(String(value).trim())
  return parts ? Number(parts[1]) * 100 + Number((parts[2] || '').padEnd(2, '0')) : 0
}

export function moneyText(amount: number) {
  return amount > 0 ? (amount / 100).toFixed(2) : '—'
}

// Monetary inputs use cents. Rates use hundredths of a 折, so 5 折 is 500/1000.
function marginRatio(retail: number, cost: number, value: number, kind: string) {
  if (!isMarginType(kind) || ![retail, cost, value].every(Number.isSafeInteger)
    || cost <= 0 || retail - cost <= 1 || value <= 0) return null
  const gross = retail - cost
  const n = kind === marginRate ? value : kind === marginFixed ? gross - value : value - cost
  const d = kind === marginRate ? 1000 : gross
  return n > 0 && n < d ? { n, d } : null
}

export function marginPreview(retail: number, cost: number, value: number, regular: number, kind = legacyPrice) {
  const ratio = marginRatio(retail, cost, value, kind)
  if (!ratio || !Number.isSafeInteger(regular) || regular <= cost) return null
  const profit = Math.max(1, Number(BigInt(regular - cost) * BigInt(ratio.n) / BigInt(ratio.d)))
  return { price: cost + profit, profit }
}

export function marginFraction(retail: number, cost: number, value: number, kind = legacyPrice) {
  const ratio = marginRatio(retail, cost, value, kind)
  if (!ratio) return '—'
  if (kind === marginRate) return (value / 10) + '%'
  let a = ratio.n
  let b = ratio.d
  while (b) [a, b] = [b, a % b]
  if (ratio.d / a > 999) return '约 ' + (ratio.n / ratio.d * 100).toFixed(2) + '%'
  return ratio.n / a + '/' + ratio.d / a
}

export function skuCost(product: AdminProduct | undefined, index: number) {
  const sku = product?.skus?.filter(row => row.is_active)[index]
  return sku ? cents(product?.margin_costs?.[sku.id] ?? sku.cost_price_amount) : 0
}

// The sales list uses the first enabled SKU, just like the storefront.
export function saleSummary(product: AdminProduct | undefined, sale: AdminPromotion | undefined) {
  const sku = product?.skus?.find(row => row.is_active)
  const retail = cents(sku?.price_amount ?? product?.price_amount)
  const cost = sku ? skuCost(product, 0) : cents(product?.cost_price_amount)
  const quote = sale && marginPreview(retail, cost, cents(sale.value), retail, sale.type)
  return { retail, price: quote?.price }
}

export function beijingTime(date: string | number) {
  const ms = typeof date === 'string' ? Date.parse(date) : date
  return Number.isFinite(ms) ? new Date(ms + 8 * 3600000).toISOString().slice(0, 16) : ''
}

export function saleWindow(rows: AdminPromotion[], now: number) {
  const sales: Record<number, AdminPromotion> = {}
  for (const row of rows) {
    if (!isMarginType(row.type) || !row.is_active || !(Date.parse(row.ends_at || '') > now)) continue
    const current = sales[row.scope_ref_id]
    if (!current || Date.parse(row.starts_at || '') < Date.parse(current.starts_at || '')) sales[row.scope_ref_id] = row
  }
  return sales
}

export function saleStatus(row: AdminPromotion, now: number) {
  return Date.parse(row.starts_at || '') > now ? '待开始' : '进行中'
}

export function salePeriod(row: AdminPromotion, now: number) {
  const future = saleStatus(row, now) === '待开始'
  const stamp = beijingTime((future ? row.starts_at : row.ends_at) || '')
  return stamp.slice(5).replace('T', ' ') + (future ? ' 开始' : ' 结束')
}
