import { api } from './client'

export type PAIPLUSManualStatus = 'used' | 'unused' | 'invalid'
export interface PAIPLUSManualReview {
  id: string
  status: PAIPLUSManualStatus
  previous_status: string
  actor: string
  created_at: number
  reason?: string
}
export interface PAIPLUSCard {
  id: string
  code: string
  source_code: string
  source_site?: string | null
  reference: string
  order_id: number
  order_no: string
  product_id: number
  sku_id: number
  label: string
  status: string
  local_status: string
  created_at: number
  updated_at: number
  revoked_at: number
  upstream_checked_at: number
  upstream: { status: string; used: boolean | null; can_resubmit: boolean; plan?: string; used_at?: string | number; scope?: 'card' | 'partner_order'; source?: string; message?: string } | null
  submitted: boolean
  attempt_state: string | null
  manual_review?: PAIPLUSManualReview | null
  capabilities?: { status_scope: 'card' | 'partner_order'; can_revoke: boolean; revoke_message: string | null }
}
export interface PAIPLUSDetail extends PAIPLUSCard {
  manual_controls?: { expected_state: string; options: Array<{ status: PAIPLUSManualStatus; label: string; allowed: boolean; reason: string }> }
  manual_history?: PAIPLUSManualReview[]
  operations: Array<{ id: string; state: string; actor: string; reason: string; message: string | null; created_at: number; finished_at: number | null }>
  audit: Array<{ action: string; actor: string; at: number }>
}
export interface PAIPLUSList {
  cards: PAIPLUSCard[]
  total: number
  page: number
  page_size: number
  counts: Record<string, number>
}
const options = { cache: 'no-store', timeout: 35000 }
export const paiplusAPI = {
  async list(input: { query: string; status: string; page: number; page_size: number }) {
    const response = await api.post('/admin/card-secrets/paiplus/query', input, options)
    return response.data.data as PAIPLUSList
  },
  async reveal(card_id: string) {
    const response = await api.post('/admin/card-secrets/paiplus/reveal', { card_id }, options)
    return response.data.data as PAIPLUSDetail
  },
  async check(card_id: string) {
    const response = await api.post('/admin/card-secrets/paiplus/check', { card_id }, options)
    return response.data.data as PAIPLUSCard
  },
  async revoke(card_id: string, reason: string, request_id: string) {
    const response = await api.post('/admin/card-secrets/paiplus/revoke', { card_id, reason, request_id, confirmed: true }, options)
    return response.data.data as { card: PAIPLUSCard; destroyed: boolean; operation_id: string }
  },
  async manualStatus(card_id: string, status: PAIPLUSManualStatus, reason: string, request_id: string, expected_state: string) {
    const response = await api.post('/admin/card-secrets/paiplus/manual-status', { card_id, status, reason, request_id, expected_state, confirmed: true }, options)
    return response.data.data as { card: PAIPLUSCard; review: PAIPLUSManualReview }
  },
}
