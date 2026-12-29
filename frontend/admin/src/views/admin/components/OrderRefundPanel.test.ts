import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import type { AdminOrder } from '@/api/types'
import i18n from '@/i18n'
import OrderRefundPanel from './OrderRefundPanel.vue'

const mocks = vi.hoisted(() => ({ manual:vi.fn(), wallet:vi.fn(), success:vi.fn(), allowed:new Set<string>() }))
vi.mock('@/api/admin', () => ({ adminAPI:{ manualRefundOrder:mocks.manual, refundOrderToWallet:mocks.wallet } }))
vi.mock('@/stores/auth', () => ({ useAdminAuthStore:() => ({ hasPermission:(p:string) => mocks.allowed.has(p) }) }))
vi.mock('@/utils/notify', () => ({ notifySuccess:mocks.success }))
const walletPermission = 'POST:/admin/orders/:id/refund-to-wallet'
const manualPermission = 'POST:/admin/orders/:id/manual-refund'
let app:App, host:HTMLDivElement
const flush = async () => { await Promise.resolve(); await nextTick(); await nextTick() }
const buttons = () => [...host.querySelectorAll('button')]
const button = (name:string) => buttons().find(el => el.textContent?.trim() === name)!
const click = async (name:string) => { button(name).click(); await flush() }
const fill = async (value:string) => {
  const input = host.querySelector<HTMLInputElement>('input[inputmode="decimal"]')!
  input.value = value; input.dispatchEvent(new Event('input', { bubbles:true })); await flush()
}
const mount = async (userId = 0, refundable = 100) => {
  host = document.createElement('div'); document.body.append(host)
  const order = { id:81, order_no:'DEMO-81', user_id:userId, currency:'CNY' } as AdminOrder
  app = createApp({ render:() => h(OrderRefundPanel, { order, refundable }) })
  app.use(i18n); app.mount(host); await flush()
}
beforeEach(() => {
  vi.clearAllMocks()
  mocks.allowed.clear(); mocks.allowed.add(walletPermission); mocks.allowed.add(manualPermission)
  mocks.manual.mockResolvedValue({}); mocks.wallet.mockResolvedValue({})
})
afterEach(() => { app?.unmount(); host?.remove() })

describe('order refund confirmation', () => {
  it('reviews the same guest order and exact amount before making one record-only request', async () => {
    await mount()
    expect(button('退至站内钱包')).toBeUndefined()
    expect(host.querySelector('[role="checkbox"]')?.getAttribute('aria-checked')).toBe('false')
    await fill('12.3'); await click('核对退款信息')
    expect(host.textContent).toContain('DEMO-81')
    expect(host.textContent).toContain('12.30 CNY')
    expect(host.textContent).toContain('本次仅登记')
    expect(host.textContent).toContain('保留原手续费成本')
    expect(mocks.manual).not.toHaveBeenCalled()
    const save = button('确认登记已完成的退款'); save.click(); save.click(); await flush()
    expect(mocks.manual).toHaveBeenCalledExactlyOnceWith(81, { amount:'12.30', remark:undefined, payment_fee_refunded:false })
    expect(mocks.wallet).not.toHaveBeenCalled()
  })
  it('lets staff edit or cancel without writing, and only reverses fees explicitly checked', async () => {
    await mount(); await fill('10')
    host.querySelector<HTMLElement>('[role="checkbox"]')!.click(); await flush()
    await click('核对退款信息')
    expect(host.textContent).toContain('按本次退款比例冲回手续费')
    await click('返回修改'); expect(mocks.manual).not.toHaveBeenCalled()
    await fill('9.50'); await click('核对退款信息'); await click('确认登记已完成的退款')
    expect(mocks.manual).toHaveBeenCalledWith(81, expect.objectContaining({ amount:'9.50',payment_fee_refunded:true }))
  })
  it.each([
    [' 000.3 ', '0.30', 100],
    ['.07', '0.07', 100],
    ['80000000000000.01', '80000000000000.01', 80000000000001],
  ] as const)('submits the exact decimal shown for %s', async (input, expected, refundable) => {
    await mount(0, refundable)
    await fill(input)
    await click('核对退款信息')
    expect(host.textContent).toContain(expected + ' CNY')
    await click('确认登记已完成的退款')
    expect(mocks.manual).toHaveBeenCalledWith(81, expect.objectContaining({ amount: expected }))
  })
  it('credits the named member wallet only, even after switching from a manually checked channel fee', async () => {
    await mount(12); await click('登记渠道退款')
    host.querySelector<HTMLElement>('[role="checkbox"]')!.click(); await flush()
    await click('退至站内钱包'); await fill('7'); await click('核对退款信息')
    expect(host.textContent).toContain('会员 #12 的站内钱包')
    expect(host.textContent).toContain('保留原手续费成本')
    expect(mocks.wallet).not.toHaveBeenCalled()
    await click('确认退至站内钱包')
    expect(mocks.wallet).toHaveBeenCalledExactlyOnceWith(81, { amount:'7.00', remark:undefined })
    expect(mocks.manual).not.toHaveBeenCalled()
  })
  it.each(['0','-1','1.001','1e2','101'])('rejects an invalid or excessive amount %s', async raw => {
    await mount(); await fill(raw); await click('核对退款信息')
    expect(host.querySelector('[role="alert"]')).toBeTruthy()
    expect(button('确认登记已完成的退款')).toBeUndefined()
    expect(mocks.manual).not.toHaveBeenCalled()
  })
  it('keeps write actions hidden for a read-only operator', async () => {
    mocks.allowed.clear(); await mount(12)
    expect(host.querySelector('form')).toBeNull()
    expect(host.textContent).toContain('没有此订单的退款操作权限')
  })
  it('does not substitute the wallet path when manual registration fails', async () => {
    mocks.manual.mockRejectedValueOnce(new Error('登记失败'))
    await mount(12); await click('登记渠道退款'); await fill('2'); await click('核对退款信息'); await click('确认登记已完成的退款')
    expect(host.querySelector('[role="alert"]')?.textContent).toContain('登记失败')
    expect(mocks.wallet).not.toHaveBeenCalled()
    expect(button('确认登记已完成的退款')).toBeUndefined()
  })
})
