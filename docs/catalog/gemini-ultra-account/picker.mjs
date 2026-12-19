// Supply rows to the existing Gemini radio group. The public price resolver
// includes member prices and individual agreements. Never embed prices here.
export function geminiUltraChoices(product, variants, locale, currency, resolvePrice) {
  if (product?.slug !== 'gemini-ultra-account' || product.fulfillment_type !== 'manual' ||
      locale !== 'zh-CN' || currency !== 'CNY' || product.wholesale_prices?.length ||
      product.timed_offer || !variants.length) return null

  const labels = new Map([
    ['5× 成品（质保首登）', ['5× 成品', '质保首登']],
    ['5× 成品（带 RT，可直接导入凭证）', ['5× 成品', '带 RT，导入凭证']],
    ['5× 成品（仅限网页版，质保首登）', ['5× 仅限网页版', '质保首登']],
    ['20× 成品（仅限网页版，质保首登）', ['20× 仅限网页版', '质保首登']],
  ])
  const choices = []
  for (const sku of variants) {
    const label = sku.spec_values?.['规格']
    const fields = labels.get(label)
    const amount = resolvePrice(product, sku)
    if (!fields || !amount || sku.timed_offer || sku.price_unavailable) return null
    const [edition, detail] = fields
    choices.push({
      sku, id: Number(sku.id), label, edition, detail, amount,
      order: choices.length, compact: edition + ' · ' + detail,
      // The full-width row is reserved for an unpaired option on Pro.
      web: false,
    })
  }
  return choices
}
