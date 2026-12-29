import type { AdminOrder } from '../api/types'

export const markDeliveredPermission = 'POST:/admin/orders/:id/mark-delivered'

export function manualDeliveryTargets(order: AdminOrder): AdminOrder[] {
  const paid = (o: AdminOrder) => !!o.paid_at && !o.canceled_at && !o.fulfillment && Number(o.refunded_amount ?? 0) === 0
  if (!paid(order) || !['paid', 'fulfilling', 'partially_delivered'].includes(order.status)) return []
  const children = order.children?.length ? order.children : [order]
  return children.filter(child => {
    if (child !== order && child.parent_id !== order.id) return false
    if (!paid(child) || !['paid', 'fulfilling'].includes(child.status) || child.children?.length) return false
    const items = child.items ?? []
    const route = items[0]?.fulfillment_type
    return (route === 'upstream' || route === 'auto') &&
      items.every(item => item.fulfillment_type === route && item.quantity > 0)
  })
}

// The flag is set by checkout on the SKU snapshot. Other manual products
// retain their existing labels, form options and status controls.
export const usesDeliveryNotice = (order?: AdminOrder | null) =>
  !!order?.items?.some(item =>
    item.fulfillment_type === 'manual' && item.sku_snapshot?.manual_delivery_notice === true,
  )

export const isWaitingForDelivery = (order?: AdminOrder | null): boolean => {
  if (!order || !['paid', 'fulfilling'].includes(order.status) || order.fulfillment) return false
  if (order.children?.length) return order.children.every(isWaitingForDelivery)
  return usesDeliveryNotice(order) && Number(order.refunded_amount || 0) === 0
}

export const deliveryLabels = (locale: string) => locale === 'en-US'
  ? { pending: 'Paid · awaiting delivery', content: 'Delivery contents', submit: 'Complete order', hint: 'Enter the delivery contents. An email will tell the customer to check their order.' }
  : locale === 'zh-TW'
    ? { pending: '已付款待交付', content: '交付內容', submit: '完成訂單', hint: '請填寫交付內容。完成後，系統會寄信提醒顧客到訂單中領取。' }
    : { pending: '已付款待交付', content: '交付内容', submit: '完成订单', hint: '请填写交付内容。完成后，系统会发邮件提醒顾客到订单中领取。' }
