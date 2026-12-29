import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import MappedStockImport from './MappedStockImport.vue'
import { parseStockCSV } from '@/utils/stockCsv'
import { parseStockInput } from '@/utils/stockSource'

const api = vi.hoisted(() => ({ verifyStock: vi.fn(), importStock: vi.fn(), listStockTargets: vi.fn() }))
vi.mock('@/api/mappedStock', () => api)
vi.mock('@/stores/auth', () => ({ useAdminAuthStore: () => ({ hasPermission: () => true }) }))

const target = { product_id: 30, sku_id: 30, sku_code: 'QZWEB-5', product_name: 'Plus' }
const ready = { state: 'ready', ticket: 'initial', target }
let app: App
let host: HTMLElement

beforeEach(async () => {
  vi.useFakeTimers()
  vi.resetAllMocks()
  api.listStockTargets.mockResolvedValue([
    target,
    { ...target, product_id: 31, sku_id: 31, sku_code: 'QZWEB-6', product_name: 'Pro' },
    { ...target, product_id: 31, sku_id: 32, sku_code: 'QZWEB-55', product_name: 'Pro' },
  ])
  host = document.createElement('div')
  app = createApp(MappedStockImport)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} } }))
  app.mount(host)
  await vi.advanceTimersByTimeAsync(0)
  await nextTick()
})
afterEach(() => {
  app.unmount()
  vi.useRealTimers()
})

async function select(id: string, value: number | string) {
  const field = host.querySelector<HTMLSelectElement>(id)!
  field.value = String(value)
  field.dispatchEvent(new Event('change'))
  await nextTick()
}
async function enter(raw: string) {
  const input = host.querySelector('textarea')!
  input.value = raw
  input.dispatchEvent(new Event('input'))
  await vi.advanceTimersByTimeAsync(510)
  await nextTick()
}
async function commit() {
  host.querySelector<HTMLButtonElement>('button.primary')!.click()
  await vi.advanceTimersByTimeAsync(0)
  await nextTick()
}

describe('上游卡密映射入库', () => {
  it('直接列出已上架商品，多个规格须选定后核验，切换会使旧核验失效', async () => {
    api.verifyStock.mockResolvedValue({ ...ready, manual_plan: true })
    expect(host.querySelector('#mapped-product')!.textContent).toContain('Plus')
    await enter('SIMULATED-DDDD')
    expect(api.verifyStock).not.toHaveBeenCalled()
    await select('#mapped-product', 31)
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock).not.toHaveBeenCalled()
    await select('#mapped-sku', 32)
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock).not.toHaveBeenCalled()
    await select('#mapped-provider', 'wudi')
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock.mock.calls[0]?.[0]).toBe('wudi')
    expect(api.verifyStock.mock.calls[0]?.[2]).toMatchObject({ product_id: 31, sku_id: 32 })
    await select('#mapped-product', 30)
    expect(host.querySelector('button.primary')?.hasAttribute('disabled')).toBe(true)
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock.mock.calls[1]?.[2]).toEqual(target)
    expect(host.textContent).toContain('管理员指定')
  })

  it('按原交付域名核验，冲突域名阻止整批，换下一批时重新选择', async () => {
    api.verifyStock.mockResolvedValue(ready)
    api.importStock.mockResolvedValue({ state: 'imported' })
    await select('#mapped-product', 30)
    await enter('兑换站：wudi.cdk.bar\n卡密：SIMULATED-PREPAID')
    await select('#mapped-provider', 'legacy')
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock).not.toHaveBeenCalled()
    expect(host.textContent).toContain('请核对卡密中的兑换域名')
    await select('#mapped-provider', 'wudi')
    await vi.advanceTimersByTimeAsync(510)
    expect(api.verifyStock).toHaveBeenCalledWith('wudi', 'SIMULATED-PREPAID', target)
    await commit()
    await enter('SIMULATED-NEXT')
    expect(host.querySelector<HTMLSelectElement>('#mapped-provider')!.value).toBe('')
    expect(api.verifyStock).toHaveBeenCalledTimes(1)
  })

  it('CSV 中的来源与粘贴原文一样逐批核对，来源列不能插入额外卡号', () => {
    const raw = parseStockCSV('source_code,source_site\nCODE-ONE,wudi.cdk.bar\nCODE-TWO,cdk.bar').join('\n')
    expect(parseStockInput(raw)).toMatchObject({ invalidSite: true, codes: ['CODE-ONE', 'CODE-TWO'] })
    expect(() => parseStockCSV('source_code,source_site\nCODE-ONE,"cdk.bar\nEXTRA-CODE"')).toThrow()
    const labeled = parseStockCSV('上游卡密,上游兑换站域名\nCODE-ONE,https://cdk.bar/').join('\n')
    expect(parseStockInput(labeled)).toEqual({ invalidSite: false, codes: ['CODE-ONE'], provider: 'legacy' })
    expect(() => parseStockCSV('source_site\ncdk.bar')).toThrow()
  })

  it('批次内去重，并且重试时只提交上次写入失败的行', async () => {
    api.verifyStock.mockResolvedValue(ready)
    api.importStock
      .mockResolvedValueOnce({ state: 'imported' })
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ state: 'imported' })
    await select('#mapped-product', 30)
    await select('#mapped-provider', 'legacy')
    await enter('SIMULATED-AAAA\nSIMULATED-AAAA\nSIMULATED-BBBB')
    expect(api.verifyStock).toHaveBeenCalledTimes(2)
    await commit()
    expect(host.querySelectorAll('.status.ok')).toHaveLength(1)
    expect(host.textContent).toContain('入库待重试')
    await commit()
    expect(api.importStock).toHaveBeenCalledTimes(3)
    expect(api.importStock.mock.calls[2]?.[1]).toBe(api.importStock.mock.calls[1]?.[1])
    expect(host.querySelectorAll('.status.ok')).toHaveLength(2)
    expect(host.textContent).toContain('重复卡密')
  })

  it('核验凭据临期时再次核验，发现规格变化后停止入库', async () => {
    api.verifyStock
      .mockResolvedValueOnce(ready)
      .mockResolvedValueOnce({ ...ready, target: { ...target, sku_id: 31 } })
    await select('#mapped-product', 30)
    await select('#mapped-provider', 'wudi')
    await enter('SIMULATED-CCCC')
    await vi.advanceTimersByTimeAsync(241000)
    await commit()
    expect(api.verifyStock).toHaveBeenCalledTimes(2)
    expect(api.importStock).not.toHaveBeenCalled()
    expect(host.textContent).toContain('待核对')
    expect(host.querySelector<HTMLButtonElement>('button.primary')!.disabled).toBe(true)
  })
})
