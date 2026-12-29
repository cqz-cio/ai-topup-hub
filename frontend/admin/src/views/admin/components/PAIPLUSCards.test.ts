import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import PAIPLUSCards from './PAIPLUSCards.vue'

const mock = vi.hoisted(() => ({ list: vi.fn(), reveal: vi.fn(), check: vi.fn(), revoke: vi.fn(), manualStatus: vi.fn(), allowed: true, denied: [] as string[], token: 'test-admin' }))
vi.mock('@/api/paiplus', () => ({ paiplusAPI: mock }))
vi.mock('@/stores/auth', () => ({ useAdminAuthStore: () => ({ hasPermission: (permission: string) => mock.allowed && !mock.denied.includes(permission), get token() { return mock.token } }) }))
vi.mock('@/components/ListPagination.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/ui/dialog', () => {
  const slot = { template: '<div><slot /></div>' }
  return { Dialog: { props: ['open'], template: '<div v-if="open"><slot /></div>' }, DialogScrollContent: slot, DialogDescription: slot, DialogHeader: slot, DialogTitle: slot }
})
vi.mock('@/components/ui/checkbox', () => ({ Checkbox: { props: ['modelValue'], emits: ['update:modelValue'], template: '<input type="checkbox" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)" />' } }))

const card = { id: 'test-card-12345678', code: 'PAIPLUS-••••••••••-••••••AB23', source_code: '••••••CD45', reference: 'shop:1:order:100:1', order_id: 100, order_no: 'ORDER-100', product_id: 30, sku_id: 30, label: 'ChatGPT Plus', status: 'unused', local_status: 'ready', created_at: 1, updated_at: 1, revoked_at: 0, upstream_checked_at: 0, upstream: null, submitted: false, attempt_state: null }
const controls = { expected_state: 'e'.repeat(64), options: [{ status: 'used', label: '已使用', allowed: true, reason: '' }, { status: 'unused', label: '未使用', allowed: false, reason: '存在兑换记录' }, { status: 'invalid', label: '已失效', allowed: true, reason: '' }] }
const full = { ...card, code: 'PAIPLUS-ABCDEFGH23-ABCDEFGH45', source_code: 'SOURCE-PRIVATE-TEST', operations: [], audit: [], manual_controls: controls, manual_history: [] }
let app: App | undefined
async function flush() { for (let i = 0; i < 5; i++) { await Promise.resolve(); await nextTick() } }
function button(host: HTMLElement, text: string) { return [...host.querySelectorAll('button')].find(el => el.textContent?.trim() === text)! }
async function mount() {
  const host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(PAIPLUSCards) }); app.mount(host); await flush(); return host
}
async function confirmDestroy(host: HTMLElement) {
  const reason = host.querySelector<HTMLTextAreaElement>('#paiplus-revoke-reason')!
  reason.value = '客户退款'; reason.dispatchEvent(new Event('input'))
  const check = host.querySelector<HTMLInputElement>('input[type="checkbox"]')!; check.checked = true; check.dispatchEvent(new Event('change'))
  await flush(); button(host, '检查并销毁本站卡密').click(); await flush()
}
beforeEach(() => {
  vi.clearAllMocks(); mock.allowed = true; mock.denied = []; mock.token = 'test-admin'
  mock.list.mockResolvedValue({ cards: [{ ...card }], total: 1, page: 1, page_size: 20, counts: { unused: 1 } })
  mock.reveal.mockResolvedValue({ ...full })
})

async function fillManual(host: HTMLElement) {
  button(host, '手动修改状态').click(); await flush()
  const input = host.querySelector<HTMLTextAreaElement>('#paiplus-manual-reason')!
  input.value = '已向上游人工核对'; input.dispatchEvent(new Event('input')); await flush()
  const checkbox = input.closest('form')!.querySelector<HTMLInputElement>('input[type="checkbox"]')!
  checkbox.checked = true; checkbox.dispatchEvent(new Event('change')); await flush()
}

describe('manual card status', () => {
  it('refreshes the state token after an upstream check and requires confirmation again', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    mock.check.mockResolvedValue({ ...card, upstream_checked_at: 1000 })
    mock.reveal.mockResolvedValue({ ...full, manual_controls: { ...controls, expected_state: 'f'.repeat(64) } })
    button(host, '核验上游状态').click(); await flush()
    expect(button(host, '保存人工核验结果').disabled).toBe(true)
    const check = host.querySelector('#paiplus-manual-reason')!.closest('form')!.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    check.checked = true; check.dispatchEvent(new Event('change')); await flush()
    mock.manualStatus.mockResolvedValue({ card, review: { status: 'used' } }); button(host, '保存人工核验结果').click(); await flush()
    expect(mock.manualStatus.mock.calls[0]![4]).toBe('f'.repeat(64))
  })
  it('requires a new confirmation when a concurrent update changes the state', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    mock.manualStatus.mockRejectedValue(new Error('卡密状态已变化'))
    mock.reveal.mockResolvedValue({ ...full, status: 'invalid', manual_controls: { ...controls, expected_state: 'f'.repeat(64) } })
    button(host, '保存人工核验结果').click(); await flush()
    expect(button(host, '保存人工核验结果').disabled).toBe(true); expect(host.textContent).toContain('卡密状态已变化')
    expect(mock.manualStatus).toHaveBeenCalledTimes(1)
  })
  it('requires a note and explicit confirmation then shows saved history separately from upstream', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush()
    button(host, '手动修改状态').click(); await flush(); expect(button(host, '保存人工核验结果').disabled).toBe(true)
    button(host, '取消').click(); await flush(); await fillManual(host)
    const review = { id: 'manual-request-id', status: 'used', previous_status: 'unused', reason: '已向上游人工核对', actor: 'shop-admin:42', created_at: 1000 }
    mock.manualStatus.mockResolvedValue({ card: { ...card, status: 'used', manual_review: review }, review })
    mock.reveal.mockResolvedValue({ ...full, status: 'used', manual_review: review, manual_history: [review] })
    button(host, '保存人工核验结果').click(); await flush()
    expect(mock.manualStatus).toHaveBeenCalledWith(card.id, 'used', '已向上游人工核对', expect.any(String), controls.expected_state)
    expect(host.textContent).toContain('已保存人工核验结果：已使用'); expect(host.textContent).toContain('人工修改记录')
    expect(host.textContent).toContain('shop-admin:42'); expect(host.textContent).toContain(full.source_code)
  })
  it('uses a separate permission and does not expose the action to check-only operators', async () => {
    mock.denied = ['POST:/admin/card-secrets/paiplus/manual-status']
    const host = await mount(); button(host, '查看双码与管理').click(); await flush()
    expect(button(host, '核验上游状态')).toBeTruthy(); expect(button(host, '手动修改状态')).toBeUndefined()
  })
  it('disables forbidden targets and clears confirmation after editing the note or target', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    expect(host.querySelector<HTMLOptionElement>('#paiplus-manual-status option[value="unused"]')!.disabled).toBe(true)
    const input = host.querySelector<HTMLTextAreaElement>('#paiplus-manual-reason')!; input.value = '新的核验说明'; input.dispatchEvent(new Event('input')); await flush()
    expect(button(host, '保存人工核验结果').disabled).toBe(true)
  })
  it('prevents double submission and ignores responses after close', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    let resolve!: (value: unknown) => void; mock.manualStatus.mockReturnValue(new Promise(done => { resolve = done }))
    const save = button(host, '保存人工核验结果'); save.click(); save.click(); await flush(); expect(mock.manualStatus).toHaveBeenCalledTimes(1)
    button(host, '关闭并隐藏卡密').click(); resolve({ card, review: { status: 'used' } }); await flush()
    expect(host.textContent).not.toContain(full.source_code); expect(host.textContent).not.toContain('已保存人工核验结果')
  })
  it('retains the request ID when a response is lost and the user explicitly retries', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    mock.manualStatus.mockRejectedValue(new Error('网络暂不可用')); button(host, '保存人工核验结果').click(); await flush()
    const requestID = mock.manualStatus.mock.calls[0]![3]
    button(host, '保存人工核验结果').click(); await flush(); expect(mock.manualStatus.mock.calls[1]![3]).toBe(requestID)
    expect(host.textContent).toContain('网络暂不可用')
  })
  it('recognizes a committed request after response loss instead of reporting failure or resending', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush(); await fillManual(host)
    mock.manualStatus.mockImplementation(async (_card, _status, _reason, requestID) => {
      mock.reveal.mockResolvedValue({ ...full, manual_history: [{ id: requestID, status: 'used', actor: 'shop-admin:42', created_at: 1 }] })
      throw new Error('响应丢失')
    })
    button(host, '保存人工核验结果').click(); await flush()
    expect(host.textContent).toContain('已核对保存结果：已使用'); expect(host.textContent).not.toContain('响应丢失'); expect(mock.manualStatus).toHaveBeenCalledTimes(1)
  })
})
afterEach(() => { app?.unmount(); app = undefined; document.body.replaceChildren() })

describe('PAIPLUS cards in shop administration', () => {
  it('hides both full codes until explicit detail access and clears them on close', async () => {
    const host = await mount(); expect(host.textContent).not.toContain(full.source_code)
    button(host, '查看双码与管理').click(); await flush(); expect(host.textContent).toContain(full.source_code); expect(host.textContent).toContain(full.code)
    button(host, '关闭并隐藏卡密').click(); await flush(); expect(host.textContent).not.toContain(full.source_code)
  })
  it('requires reason and confirmation, then shows successful permanent revocation', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush()
    expect(button(host, '检查并销毁本站卡密').disabled).toBe(true)
    mock.revoke.mockResolvedValue({ destroyed: true, card: { ...card, status: 'revoked', revoked_at: 1000 } })
    mock.reveal.mockResolvedValue({ ...full, status: 'revoked', revoked_at: 1000 })
    await confirmDestroy(host)
    expect(mock.revoke).toHaveBeenCalledWith(card.id, '客户退款', expect.any(String))
    expect(host.textContent).toContain('本站卡密已永久销毁'); expect(host.textContent).toContain('此操作不会自动退款')
  })
  it('shows used-card rejection without claiming revocation succeeded', async () => {
    const host = await mount(); button(host, '查看双码与管理').click(); await flush()
    mock.revoke.mockRejectedValue(new Error('卡密无效，销毁失败：该卡密已使用或上游已失效。'))
    await confirmDestroy(host); expect(host.textContent).toContain('卡密无效，销毁失败'); expect(host.textContent).not.toContain('销毁成功：')
  })
  it('ignores a late full-code response after the dialog has closed', async () => {
    let resolve!: (value: unknown) => void; mock.reveal.mockReturnValue(new Promise(done => { resolve = done }))
    const host = await mount(); button(host, '查看双码与管理').click(); await flush()
    button(host, '关闭并隐藏卡密').click(); resolve(full); await flush(); expect(host.textContent).not.toContain(full.source_code)
  })
  it('read-only permissions do not expose pair details or revoke actions', async () => {
    mock.allowed = false; const host = await mount(); expect(button(host, '查看双码与管理')).toBeUndefined(); expect(mock.reveal).not.toHaveBeenCalled()
  })
})
