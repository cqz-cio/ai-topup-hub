import selection from '../../../../internal/platform/publiccontent/pro-100.json' with { type: 'json' }
import { canPurchaseStorefrontProduct, storefrontText, type StorefrontProduct } from './storefront.ts'
import { storefrontPrice, stocked, type StorefrontPricing } from './storefrontPricing.ts'

export const pro100 = selection
const tier = new RegExp(selection.titlePattern, 'u')
const excluded = new RegExp(selection.excludePattern, 'u')

type Candidate = StorefrontProduct & StorefrontPricing & { is_active?: boolean }

export function isPro100Product(product: Pick<StorefrontProduct, 'title' | 'fulfillment_type'>): boolean {
  const title = storefrontText(product.title, 'zh-CN').replace(/\s+/gu, '').toLowerCase()
  return product.fulfillment_type === 'auto' && tier.test(title) && !excluded.test(title)
}

// The list API already applies store visibility. Match the actual catalog
// category and public tier, including products with opaque supplier URLs.
export function pro100Products(rows: readonly Candidate[], categorySlug: string): StorefrontProduct[] {
  if (!categorySlug) return []
  const choices: Array<{ product: StorefrontProduct; price: number }> = []
  for (const product of rows) {
    if (product.category?.slug !== categorySlug || !isPro100Product(product) ||
        product.is_active === false || '/products/' + product.slug === selection.path) continue
    if (!canPurchaseStorefrontProduct(product)) continue
    const skus: StorefrontPricing['skus'] = product.skus
    if (skus?.length && !skus.some(sku => sku.is_active === true && stocked(sku) && !sku.price_unavailable)) continue
    const price = storefrontPrice(product)
    if (price !== null) choices.push({ product, price })
  }
  return choices.sort((a, b) => a.price - b.price).map(item => item.product)
}

export const pro100Price = storefrontPrice
