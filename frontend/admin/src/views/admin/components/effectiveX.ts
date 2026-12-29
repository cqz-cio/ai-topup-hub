import type { AdminProduct } from '@/api/types'

type XPrice = { product_id: number; sku_id: number; price_amount: string | number }
export type PriceRow = {
  key: string
  title: string
  note: string
  search: string
  retail: string
  effective: string | null
  special: boolean
}

function cny(raw: unknown) {
  if (!/^\d+(?:\.\d{1,2})?$/.test(String(raw)) || !Number.isFinite(Number(raw))) {
    throw Error('金额格式异常')
  }
  return '¥' + Number(raw).toFixed(2)
}

// Mirrors ActiveXPrices. Never substitute the public price for a missing X price.
export function effectiveX(products: AdminProduct[], prices: XPrice[], titleOf: (p: AdminProduct) => string) {
  const saved = new Map<string, string>()
  for (const p of prices) {
    const key = p.product_id + '/' + p.sku_id
    if (!Number.isSafeInteger(p.product_id) || p.product_id < 1 || !Number.isSafeInteger(p.sku_id) ||
        p.sku_id < 0 || !(Number(p.price_amount) > 0) || saved.has(key)) throw Error('外网价格记录异常')
    saved.set(key, cny(p.price_amount))
  }

  const seen = new Set<number>()
  const rows: PriceRow[] = []
  for (const product of products) {
    if (seen.has(product.id)) throw Error('读取过程中商品发生变化')
    seen.add(product.id)
    if (!product.is_active || !product.category?.is_active) continue
    if (product.category.id !== product.category_id) throw Error('商品分类不匹配')
    const title = titleOf(product) || product.slug
    const base = saved.get(product.id + '/0')
    const options = (product.skus || []).filter(s => s.is_active)
    for (const s of options) {
      if (!s.id || (s.product_id && product.id !== s.product_id)) throw Error('规格与商品不匹配')
      const key = product.id + '/' + s.id
      const override = saved.get(key)
      const spec = Object.values(s.spec_values || {}).join(' / ') || s.sku_code || '#' + s.id
      rows.push({
        key, title, note: '#' + product.id + (options.length > 1 ? ' · ' + spec : ''),
        search: [title, ...Object.values(product.title || {}), product.id, product.slug, spec, s.sku_code].join(' ').toLowerCase(),
        retail: cny(s.price_amount ?? product.price_amount),
        effective: override ?? base ?? null, special: override !== undefined,
      })
    }
  }
  return rows
}
