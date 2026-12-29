import type { DisplayWindow, TimedOffer } from './timedOffer.ts'
import { stocked, storefrontPrice, type StorefrontPricing } from './storefrontPricing.ts'

export { storefrontPrice }

export interface StorefrontProduct extends StorefrontPricing {
  new_arrival?: DisplayWindow
  timed_offer?: TimedOffer
  id: number
  slug: string
  slug_aliases?: string[]
  title: unknown
  description?: unknown
  category?: { name?: unknown; slug?: string; slug_aliases?: string[] }
  images?: string[] | { images?: string[] }
  pricing_member_level_id?: number
  fulfillment_type?: string
  purchase_type?: string
  stock_display_mode?: string
  stock_quantity_hidden?: boolean
  auto_stock_available?: unknown
  manual_stock_available?: unknown
}

export function storefrontText(value: unknown, locale = 'zh-CN'): string {
  if (typeof value === 'string') return value.trim()
  if (!value || typeof value !== 'object') return ''
  const localized = value as Record<string, unknown>
  for (const key of [locale, 'zh-CN', 'en-US']) {
    const text = localized[key]
    if (typeof text === 'string' && text.trim()) return text.trim()
  }
  return ''
}

// Keep the directory's order, but only show categories represented in the full
// public catalog. Search and stock availability do not change this directory.
export function populatedStorefrontCategories(
  directory: readonly string[],
  productCategories: readonly string[],
): string[] {
  const populated = new Set(productCategories.filter(Boolean))
  return [...new Set([...directory.filter((name) => populated.has(name)), ...populated])]
}

export type StorefrontPriceOrder = 'asc' | 'desc'

// Use the same effective price as the card. Missing prices stay last in either
// direction; equal prices retain their original order without mutating API data.
export function sortStorefrontProducts<T extends StorefrontProduct>(
  products: readonly T[],
  order: StorefrontPriceOrder = 'asc',
): T[] {
  return products.map((product) => ({ product, price: storefrontPrice(product) }))
    .sort((a, b) => {
      if (a.price === null) return b.price === null ? 0 : 1
      if (b.price === null) return -1
      return order === 'desc' ? b.price - a.price : a.price - b.price
    })
    .map(({ product }) => product)
}

export function canPurchaseStorefrontProduct(
  product: StorefrontProduct,
): boolean {
  if (!product.slug || storefrontPrice(product) === null) return false
  if (!stocked(product)) return false
  if (product.skus?.length) {
    return product.skus.some((sku) => sku.is_active === true && stocked(sku))
  }
  return true
}

export function storefrontStockQuantity(
  product: StorefrontProduct,
): number | null {
  if (
    product.stock_display_mode !== 'exact' ||
    product.stock_quantity_hidden !== false
  ) return null
  const value = product.fulfillment_type === 'auto'
    ? product.auto_stock_available
    : product.manual_stock_available
  if (typeof value !== 'number' && typeof value !== 'string') return null
  if (typeof value === 'string' && !/^\d+$/.test(value.trim())) return null
  const quantity = Number(value)
  return Number.isSafeInteger(quantity) && quantity >= 0 ? quantity : null
}

export interface StorefrontProductPage {
  status_code: number
  data: StorefrontProduct[]
  pagination?: { total_page: number }
}

// Read every public page so categories/search also include newly added products.
// A failed page rejects the entire refresh, rather than leaving stale buy links.
export async function loadStorefrontProducts(
  readPage: (page: number) => Promise<StorefrontProductPage>,
): Promise<StorefrontProduct[]> {
  const result = new Map<string, StorefrontProduct>()
  let totalPages = 1
  for (let page = 1; page <= totalPages; page++) {
    const response = await readPage(page)
    if (response.status_code !== 0 || !Array.isArray(response.data))
      throw new Error('Invalid public product response')
    if (page === 1 && response.pagination) {
      const pages = response.pagination.total_page
      if (!Number.isSafeInteger(pages) || pages < 0)
        throw new Error('Invalid public product pagination')
      totalPages = Math.max(1, pages)
    }
    for (const product of response.data) {
      if (
        typeof product?.slug === 'string' &&
        product.slug.trim() &&
        Number.isSafeInteger(product.id) &&
        product.id > 0
      ) {
        result.set(product.slug, product)
      }
    }
  }
  return [...result.values()]
}
