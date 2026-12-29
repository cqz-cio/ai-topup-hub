import { api } from './client'

export type StockState =
  | 'ready'
  | 'used'
  | 'invalid'
  | 'duplicate'
  | 'review'
  | 'unavailable'
  | 'imported'
  | 'held'
  | 'mismatch'
export interface StockTarget {
  product_id: number
  sku_id: number
  sku_code: string
  product_name: string
  spec_values?: Record<string, unknown>
}
export interface StockResult {
  state: StockState
  plan?: string
  variant?: string
  manual_plan?: boolean
  target?: StockTarget
  ticket?: string
}
const options = { cache: 'no-store', timeout: 35000 }
export async function listStockTargets(): Promise<StockTarget[]> {
  const res = await api.get('/admin/card-secrets/paiplus/stock-targets', options)
  if (!Array.isArray(res.data.data)) throw new Error('Invalid stock target list')
  return res.data.data
}
export async function verifyStock(
  provider: string,
  source: string,
  target: StockTarget,
): Promise<StockResult> {
  const { product_id, sku_id, sku_code } = target
  const res = await api.post(
    '/admin/card-secrets/paiplus/stock-check',
    { provider, source_code: source, product_id, sku_id, sku_code },
    options,
  )
  return res.data.data
}
export async function importStock(row: StockResult, requestId: string): Promise<StockResult> {
  const { sku_id, product_id, sku_code } = row.target!
  const res = await api.post(
    '/admin/card-secrets/paiplus/stock-import',
    { sku_id, product_id, sku_code, ticket: row.ticket, request_id: requestId, confirmed: true },
    options,
  )
  return res.data.data
}
