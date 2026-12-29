import test from 'node:test'
import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import { Store } from '../server/store.mjs'
import { vault } from '../server/security.mjs'
import { RedemptionService } from '../server/service.mjs'
import { MockPartner } from '../server/mock.mjs'
import { applyOrderSites } from '../server/delivery-source.mjs'
import { checkStock, issueStock, deliverStock, matchLegacyStock } from '../server/mapped-stock.mjs'

const actor = 'shop-admin:7',
  provider = 'legacy',
  source = 'MOCK-STOCK-PREPAID-12K4'
const meta = { product_id: 30, sku_id: 30, sku_code: 'QZWEB-5', label: 'ChatGPT Plus' }
function fixture(t) {
  const store = new Store(':memory:')
  t.after(() => store.close())
  const partner = new MockPartner(store)
  partner.seed(source, 'success', 'gpt')
  const service = new RedemptionService({
    store,
    vault: vault(randomBytes(32).toString('base64')),
    partner,
    mock: true,
    publicOrigin: 'https://redemption.example',
  })
  return { service, partner, store }
}
const verify = (service) => checkStock(service, { provider, source_code: source }, actor)

test('order details supply sites by exact source code while preserving delivery order', () => {
  const original = [{ source: 'VOUCHER-A' }, { source: 'VOUCHER-B', provider: 'wudi' }]
  const details = [
    { source: 'VOUCHER-B', provider: 'wudi' },
    { source: 'VOUCHER-A', provider: 'legacy' },
  ]
  const parse = (text, quantity) => {
    const rows = JSON.parse(text)
    assert.equal(rows.length, quantity)
    return rows
  }
  assert.deepEqual(applyOrderSites(original, JSON.stringify(details), parse), [
    { source: 'VOUCHER-A', provider: 'legacy', basis: 'order_detail' },
    original[1],
  ])
  for (const change of [{ source: 'VOUCHER-C' }, { provider: 'legacy' }, { provider: '' }]) {
    assert.throws(() =>
      applyOrderSites(original, JSON.stringify([{ ...details[0], ...change }, details[1]]), parse),
    )
  }
  assert.equal(original[0].provider, undefined)
})

test('stock tickets require positive card evidence, exact variants and a configured source', async (t) => {
  const { service, partner } = fixture(t)
  assert.equal((await verify(service)).sku_code, 'QZWEB-5')
  for (const [plan, country, flow, expected] of [
    ['pro_20x', 'PH', 'direct', 'QZWEB-55'],
    ['pro_20x', 'PH', '', null],
    ['pro_20x_renew', 'PH', '', 'QZWEB-7'],
    ['pro_20x', 'PH', 'card_attach', 'QZWEB-7'],
    ['pro_50x', 'EG', 'direct', null],
    ['pro_50x', 'CL', 'direct', 'QZWEB-58'],
    ['pro', 'PH', 'direct', null],
    ['pro_20x', 'US', 'direct', null],
    ['plus_half', 'PH', 'direct', null],
    ['plus', 'PH', 'unknown', null],
  ]) {
    assert.equal(
      matchLegacyStock({ plan, product: 'gpt', payment_country: country, plan_flow: flow })?.sku_code ?? null,
      expected,
    )
  }
  partner.call = async () => ({ cdk_code: source, status: 'unused', used: false })
  assert.equal((await verify(service)).state, 'review')
  partner.call = async () => ({ cdk_code: 'OTHER-CODE', status: 'unused', used: false, can_resubmit: true })
  assert.equal((await verify(service)).state, 'review')
  service.links = { partner: { cardStatus: async () => ({ scope: 'card', status: 'unused', used: false }) } }
  assert.equal((await checkStock(service, { provider: 'wudi', source_code: source }, actor)).state, 'review')
  service.links.partner.cardStatus = async () => ({ scope: 'card', status: 'used', used: true })
  assert.equal((await checkStock(service, { provider: 'wudi', source_code: source }, actor)).state, 'used')
})

test('manual plans bind a positively verified Wudi card to one selected product and SKU', async (t) => {
  const { service, store } = fixture(t)
  const status = {
    scope: 'card',
    source: 'wudi_main',
    status: 'unused',
    used: false,
    redemption_status: null,
  }
  let reply = status
  service.links = { partner: { cardStatus: async () => reply } }
  const input = { ...meta, provider: 'wudi', source_code: source }
  const preview = await checkStock(service, input, actor)
  assert.equal(preview.state, 'ready')
  assert.equal(preview.manual_plan, true)
  assert.equal(preview.plan, undefined)
  assert.throws(() => issueStock(service, { ...meta, product_id: 33, ticket: preview.ticket }, actor))
  assert.throws(() => issueStock(service, { ...meta, sku_id: 33, ticket: preview.ticket }, actor))
  for (const [fields, expected] of [
    [{ status: 'used', used: true }, 'used'],
    [{ status: 'disabled' }, 'invalid'],
    [{ status: 'processing' }, 'review'],
    [{ scope: 'partner_order' }, 'review'],
    [{ used: null }, 'review'],
    [{ redemption_status: 'queued' }, 'review'],
    [{ stock_plan: { payment_country: 'EG' } }, 'mismatch'],
    [{ stock_plan: { require_plus_promo: true } }, 'mismatch'],
    [{ stock_plan_name: 'ChatGPT Go' }, 'mismatch'],
  ]) {
    reply = { ...status, ...fields }
    const res = await checkStock(service, input, actor)
    assert.equal(res.state, expected)
    assert.equal(res.ticket, undefined)
  }
  reply = status
  const card = issueStock(service, { ...meta, ticket: preview.ticket }, actor)
  assert.equal(card.source_site, 'wudi.cdk.bar')
  assert.equal(issueStock(service, { ...meta, ticket: preview.ticket }, actor).card_id, card.card_id)
  assert.equal((await checkStock(service, { ...input, sku_id: 32 }, actor)).state, 'duplicate')
  assert.equal(store.get('SELECT status FROM cards WHERE id=?', card.card_id).status, 'inventory')
})

test('operator selection cannot override known legacy tier, region, flow or promotion', async (t) => {
  const { service, partner } = fixture(t)
  const input = { ...meta, provider, source_code: source }
  assert.equal((await checkStock(service, input, actor)).manual_plan, false)
  assert.equal((await checkStock(service, { ...input, sku_code: 'QZWEB-4' }, actor)).state, 'mismatch')
  for (const facts of [
    { plan: 'go' },
    { payment_country: 'EG' },
    { plan_flow: 'renew' },
    { require_plus_promo: true },
    { duration_months: 12 },
  ]) {
    partner.call = async () => ({
      cdk_code: source,
      status: 'unused',
      used: false,
      can_resubmit: true,
      ...facts,
    })
    assert.equal((await checkStock(service, input, actor)).state, 'mismatch')
  }
  partner.call = async () => ({
    cdk_code: source,
    status: 'unused',
    used: false,
    can_resubmit: true,
    product: 'gpt',
  })
  assert.equal((await checkStock(service, input, actor)).manual_plan, true)
  assert.equal((await checkStock(service, { ...input, sku_code: 'NOT-A-CARD-PLAN' }, actor)).state, 'invalid')
})

test('a later legacy preview that reports a used, disabled or busy card prevents manual import', async (t) => {
  const { service, partner, store } = fixture(t)
  const unused = { cdk_code: source, status: 'unused', used: false, can_resubmit: true }
  for (const [details, expected] of [
    [{ used: true }, 'used'],
    [{ status: 'disabled' }, 'invalid'],
    [{ status: 'processing' }, 'review'],
    [{ can_resubmit: false }, 'review'],
  ]) {
    partner.call = async (operation) => (operation === 'lookup' ? unused : { cdk_code: source, ...details })
    const result = await checkStock(service, { ...meta, source_code: source, provider }, actor)
    assert.equal(result.state, expected)
    assert.equal(result.ticket, undefined)
  }
  assert.equal(store.get('SELECT COUNT(*) n FROM cards').n, 0)
})

test('CDK inventory recovers a lost import response, then binds only to the matching order', async (t) => {
  const { service, store, partner } = fixture(t)
  const result = await verify(service)
  assert.equal(result.state, 'ready')
  assert.ok(!JSON.stringify(result).includes(source))
  assert.equal(store.get('SELECT COUNT(*) n FROM cards').n, 0)
  const input = { ...meta, ticket: result.ticket }
  assert.throws(() => issueStock(service, input, 'shop-admin:8'))
  assert.throws(() => issueStock(service, { ...input, sku_code: 'QZWEB-55' }, actor))
  const card = issueStock(service, input, actor)
  assert.equal(card.source_site, 'cdk.bar')
  assert.deepEqual(issueStock(service, input, actor), card)
  const recovery = await verify(service)
  assert.equal(recovery.card_id, card.card_id)
  assert.equal(issueStock(service, { ...meta, ticket: recovery.ticket }, actor).card_id, card.card_id)
  assert.equal(service.management.list({}).total, 0)
  assert.throws(() => service.management.detail(card.card_id, actor))
  assert.throws(() => service.reveal(card.card_id))
  const row = store.get('SELECT * FROM cards WHERE id=?', card.card_id)
  assert.throws(() => service.issue([{ reference: row.reference, source_code: source, provider }]))
  const local = service.vault.decrypt(row.code_enc)
  assert.notEqual(row.source_enc, source)
  assert.equal(service.vault.decrypt(row.source_enc), source)
  await assert.rejects(() => service.preview(local, 'device-stock-test-customer-001'))
  assert.throws(() =>
    deliverStock(service, {
      ...meta,
      order_id: 90,
      order_no: 'DEMO-90',
      card_ids: [card.card_id, 'not-a-valid-id'],
    }),
  )
  assert.equal(store.get('SELECT order_id FROM cards WHERE id=?', card.card_id).order_id, 0)
  const order = { ...meta, order_id: 90, order_no: 'DEMO-90', card_ids: [card.card_id] }
  assert.throws(() => deliverStock(service, { ...order, sku_id: 31 }), { code: 'STOCK_CONFLICT' })
  assert.equal(store.get('SELECT status FROM cards WHERE id=?', card.card_id).status, 'inventory')
  const delivery = deliverStock(service, order)
  assert.deepEqual(deliverStock(service, order), delivery)
  assert.equal(delivery.cards[0].code, local)
  assert.ok(!JSON.stringify(delivery).includes(source))
  assert.throws(() => deliverStock(service, { ...order, order_id: 91 }), { code: 'STOCK_CONFLICT' })
  assert.throws(() => deliverStock(service, { ...order, order_no: 'OTHER' }), { code: 'STOCK_CONFLICT' })
  const bound = store.get('SELECT source_provider,order_id FROM cards WHERE id=?', card.card_id)
  assert.equal(bound.source_provider, 'legacy')
  assert.equal(bound.order_id, 90)
})

test('Wudi stock is delivered once and remains bound to the paid order', async (t) => {
  const { service, store, partner } = fixture(t)
  service.links = { latest: () => null, partner: { cardStatus: async () => ({ scope: 'card', source: 'wudi_main', status: 'unused', used: false }) } }
  const preview = await checkStock(service, { ...meta, provider: 'wudi', source_code: source }, actor)
  const card = issueStock(service, { ...meta, ticket: preview.ticket }, actor)
  const local = service.vault.decrypt(store.get('SELECT code_enc FROM cards WHERE id=?', card.card_id).code_enc)
  const order = { ...meta, order_id: 90, order_no: 'DEMO-90', card_ids: [card.card_id] }
  const delivery = deliverStock(service, order)
  assert.deepEqual(deliverStock(service, order), delivery)
  assert.equal(delivery.cards[0].code, local)
  assert.ok(!JSON.stringify(delivery).includes(source))
  assert.equal((await verify(service)).state, 'duplicate')
  assert.equal(service.management.list({}).cards[0].order_id, 90)
  assert.throws(() => deliverStock(service, { ...order, order_id: 91 }))
  assert.throws(() => deliverStock(service, { ...order, sku_id: 31 }))
  assert.doesNotThrow(() => service.assertUsable(service.card(local)))
  assert.ok(partner.calls.every((c) => ['lookup', 'preview'].includes(c.operation)))
})

test('used, invalid, duplicate and unavailable supplier cards never create inventory', async (t) => {
  const { service, store, partner } = fixture(t)
  store.run("UPDATE mock_tasks SET status='completed' WHERE code=?", source)
  assert.equal((await verify(service)).state, 'used')
  assert.equal((await checkStock(service, { provider, source_code: '?' }, actor)).state, 'invalid')
  assert.equal(
    (await checkStock(service, { provider, source_code: 'UNKNOWN-STOCK-CODE' }, actor)).state,
    'invalid',
  )
  partner.call = async () => {
    throw Error('offline')
  }
  assert.equal((await verify(service)).state, 'unavailable')
  service.issue([{ reference: 'shop:1:order:3:1', source_code: source, provider }])
  assert.equal((await verify(service)).state, 'duplicate')
  assert.equal(store.get("SELECT COUNT(*) n FROM cards WHERE reference LIKE 'stock:%'").n, 0)
})
