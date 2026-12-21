import { Problem } from './security.mjs'

export function redemptionDomain(provider) {
  if (provider === 'legacy') return 'cdk.bar'
  if (provider === 'wudi') return 'wudi.cdk.bar'
  return null
}

// Retain the original receipt, card order and contents. Only fill a missing
// site from the same supplier order when every original code matches exactly.
export function applyOrderSites(records, orderPayload, parseDelivery) {
  if (orderPayload === undefined) return records
  const conflict = () =>
    new Problem('CARD_ROUTE_REVIEW', '上游订单明细与原交付的卡密或兑换站不一致，请核对原订单。', 409)
  if (typeof orderPayload !== 'string' || !orderPayload.trim() || Buffer.byteLength(orderPayload) > 200000)
    throw conflict()
  const details = parseDelivery(orderPayload, records.length)
  const sites = new Map(details.map((row) => [row.source, row.provider]))
  if (details.some((row) => row.account) || records.some((row) => row.account)) throw conflict()
  return records.map((row) => {
    const provider = sites.get(row.source)
    if (!redemptionDomain(provider) || (row.provider && row.provider !== provider)) throw conflict()
    return row.provider ? row : { ...row, provider, basis: 'order_detail' }
  })
}
