import { describe, expect, it } from 'vitest'
import type { AdminOrder } from '../api/types'
import { deliveryLabels, isWaitingForDelivery, usesDeliveryNotice } from './manualDelivery'

const product = (status = 'paid', enabled = true) => ({
  id: 2, status, items: [{ fulfillment_type: 'manual', sku_snapshot: { manual_delivery_notice: enabled } }],
}) as unknown as AdminOrder

describe('人工交付订单', () => {
  it('单一商品的主单和子单都能看出已付款待交付', () => {
    for (const status of ['paid', 'fulfilling']) {
      const child = product(status)
      expect(isWaitingForDelivery(child)).toBe(true)
      expect(isWaitingForDelivery({ ...child, items: [], children: [child] })).toBe(true)
    }
    expect(deliveryLabels('zh-CN').submit).toBe('完成订单')
  })
  it('混合订单只标注需要人工交付的子单', () => {
    const order = { ...product(), children: [product(), product('paid', false)] }
    expect(isWaitingForDelivery(order)).toBe(false)
    expect(usesDeliveryNotice(order.children[1])).toBe(false)
    expect(isWaitingForDelivery(order.children[0])).toBe(true)
  })
  it('未支付、已退款和已交付订单不能重复提交', () => {
    for (const status of ['pending_payment', 'canceled', 'refunded', 'delivered', 'completed']) {
      expect(isWaitingForDelivery(product(status))).toBe(false)
    }
    expect(isWaitingForDelivery({ ...product(), refunded_amount: 1 })).toBe(false)
    expect(isWaitingForDelivery({ ...product(), fulfillment: {} } as AdminOrder)).toBe(false)
  })
})
