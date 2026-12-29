import { offerDeadline } from './timedOffer.ts'
import type { CartItem } from '../stores/cart'
import { amountToCents, centsToAmount } from './money.ts'
import { resolveCatalogSkuPrice } from './memberPricing.ts'

// Keep the base price for original totals and the current user's display price separately.
// Order previews still determine the amount charged.
export const resolveCartPricingSnapshot = (product: any, sku: any, userId = 0): Partial<CartItem> => {
  const priceUnavailable = sku?.price_unavailable === true
  const patch: Partial<CartItem> = {
    priceUnavailable,
    displayPriceAmount: priceUnavailable ? undefined : resolveCatalogSkuPrice(product, sku) ?? undefined,
    userPriceAmount: userId > 0 && sku?.user_price_amount != null ? String(sku.user_price_amount) : undefined,
    promotionPriceAmount: priceUnavailable || sku?.promotion_price_amount == null ? undefined : String(sku.promotion_price_amount),
    offerUntil: !priceUnavailable && sku?.timed_offer ? offerDeadline(sku.timed_offer) : undefined,
    pricingUserId: userId,
    memberLevelId: Number(product?.pricing_member_level_id || 0),
    memberDiscountRate: String(product?.member_discount_rate || '100'),
    memberPrices: Array.isArray(product?.member_prices) ? product.member_prices : undefined,
    wholesalePrices: Array.isArray(product?.wholesale_prices)
      ? product.wholesale_prices
      : undefined,
  }

  const priceCents = amountToCents(sku?.retail_price_amount ?? sku?.price_amount)
  if (priceCents !== null && priceCents > 0) {
    patch.priceAmount = centsToAmount(priceCents)
  }

  return patch
}
