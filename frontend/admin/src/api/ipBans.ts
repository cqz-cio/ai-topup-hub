import { api } from './client'

export type GatewayState = 'ready' | 'pending' | 'unverified'
export interface IPRule {
  id: number
  address: string
  scope: 'global' | 'order' | 'inactive'
  reason: string
  public_reason?: string
  created_by: number
  created_at: string
  expires_at: string | null
  revoked_at: string | null
  revoked_by: number
  replaces_id?: number
}
export interface IPBanList {
  rows: IPRule[]
  total: number
  now: string
  gateway: GatewayState
}
export const ipBans = {
  async list(page: number, address: string, state: string): Promise<IPBanList> {
    const result = await api.get('/admin/ip-bans', { params: { page, address, state, page_size: 20 }, cache: 'no-store' })
    return result.data.data
  },
  async create(address: string, reason: string, hours: number, replaces_id?: number, publicReason = '') {
    await api.post('/admin/ip-bans', { address, reason, hours, replaces_id, public_reason: publicReason })
  },
  async revoke(id: number) {
    await api.post(`/admin/ip-bans/${id}/revoke`)
  },
}
