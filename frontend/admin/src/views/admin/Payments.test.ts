import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import i18n from '@/i18n'
import Payments from './Payments.vue'

const api = vi.hoisted(() => ({ list: vi.fn(), channels: vi.fn(), exportCSV: vi.fn(), detail: vi.fn() }))
vi.mock('@/api/admin', () => ({
  adminAPI: { getPayments: api.list, getPaymentChannels: api.channels, exportPayments: api.exportCSV, getPayment: api.detail },
}))

vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))
vi.mock('@/components/ComplianceGuardWrapper.vue', () => ({ default: { template: '<slot />' } }))
vi.mock('@/components/ListPagination.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/ui/dialog', () => {
  const slot = { template: '<div><slot /></div>' }
  return { Dialog: { props: ['open'], template: '<div v-if="open"><slot /></div>' }, DialogScrollContent: slot, DialogHeader: slot, DialogTitle: slot }
})
const sample = { id: 7, order_id: 5, channel_id: 3, status: 'success', amount: '0.01', currency: 'CNY', provider_type: 'epay', channel_type: 'alipay', xrpay_issue: 'delivery_delayed' }
const result = (rows: unknown[]) => ({ data: { data: rows, pagination: { page: 1, page_size: 20, total: rows.length } } })
let app: App
let host: HTMLElement
async function settle() {
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}
function toggle() { return host.querySelector<HTMLButtonElement>('button[aria-pressed]')! }
beforeEach(() => {
  vi.clearAllMocks()
  api.channels.mockResolvedValue(result([]))
  api.list.mockResolvedValue(result([]))
  host = document.createElement('div')
  document.body.append(host)
  app = createApp({ render: () => h(Payments) }).use(i18n)
})
afterEach(() => { app.unmount(); host.remove() })
describe('Alipay payment review', () => {
  it('keeps the newest filter while an older request completes', async () => {
    let release!: (value: unknown) => void
    api.list.mockImplementationOnce(() => new Promise(resolve => { release = resolve }))
    app.mount(host)
    await settle()
    api.list.mockResolvedValueOnce(result([sample]))
    toggle().click()
    await settle()
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, xrpay_review: 1 }))
    release(result([]))
    await settle()
    expect(host.textContent).toContain('收款超过 60 秒仍未自动交付')
    expect(toggle().getAttribute('aria-pressed')).toBe('true')
    api.exportCSV.mockRejectedValueOnce(new Error('offline'))
    Array.from(host.querySelectorAll('button')).find(button => button.textContent?.trim() === '导出')!.click()
    await settle()
    expect(api.exportCSV).toHaveBeenCalledWith(expect.objectContaining({ xrpay_review: 1 }))
    toggle().click()
    await settle()
    expect(api.list).toHaveBeenLastCalledWith(expect.objectContaining({ xrpay_review: undefined }))
    expect(host.textContent).not.toContain('收款超过 60 秒仍未自动交付')
  })

  it('distinguishes a query failure from no cases', async () => {
    app.mount(host)
    await settle()
    api.list.mockRejectedValueOnce(new Error('offline'))
    toggle().click()
    await settle()
    expect(host.textContent).toContain('暂时无法读取支付记录')
    expect(host.textContent).not.toContain('暂无支付记录')
  })
})
