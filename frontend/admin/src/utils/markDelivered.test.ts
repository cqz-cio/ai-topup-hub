import { describe, expect, it } from 'vitest'
import type { AdminOrder } from '../api/types'
import { manualDeliveryTargets } from './manualDelivery'

const order = (id: number, type = 'upstream') => ({
  id, order_no: 'DEMO-' + id, paid_at: '2026-12-21T04:00:00Z', status: 'fulfilling',
  items: [{ quantity: 1, fulfillment_type: type }],
} as AdminOrder)

describe('手动标记已交付', () => {
  it('仅选出当前主订单下尚未交付的自动子单', () => {
    const child = { ...order(2), parent_id: 1 }
    const parent = { ...order(1), status: 'partially_delivered', children: [
      child, { ...order(3), status: 'completed', parent_id: 1 },
      { ...order(4), parent_id: 8 }, { ...order(5, 'manual'), parent_id: 1 },
    ] }
    expect(manualDeliveryTargets(parent)).toEqual([child])
    expect(manualDeliveryTargets({ ...parent, refunded_amount: 1 })).toHaveLength(0)
    expect(manualDeliveryTargets({ ...parent, status: 'canceled' })).toHaveLength(0)
  })
  it('支持已付款的本地库存和上游订单', () => {
    for (const type of ['auto', 'upstream']) {
      const o = { ...order(1, type), status: 'paid' }
      expect(manualDeliveryTargets(o)).toEqual([o])
    }
  })
  it('排除未付款、无商品、已有交付记录、退款、取消及人工交付订单', () => {
    for (const changes of [
      { paid_at: null }, { items: [] }, { fulfillment: {} }, { refunded_amount: '0.01' },
      { canceled_at: '2026-12-21' }, order(1, 'manual'), { status: 'partially_delivered' },
      ...['refunded', 'partially_refunded', 'delivered', 'completed', 'canceled', 'pending_payment'].map(status => ({ status })),
    ]) expect(manualDeliveryTargets({ ...order(1), ...changes } as AdminOrder)).toEqual([])
  })
})
