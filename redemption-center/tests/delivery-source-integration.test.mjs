import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import test from 'node:test'
import { Store } from '../server/store.mjs'
import { vault } from '../server/security.mjs'
import { MockPartner } from '../server/mock.mjs'
import { MockWudiV2 } from '../server/mock-wudi-v2.mjs'
import { RedemptionService } from '../server/service.mjs'

test('two sites in one supplier order stay bound to their respective cards on retries', async (t) => {
  const store = new Store(':memory:')
  t.after(() => store.close())
  const partner = new MockPartner(store)
  const service = new RedemptionService({
    store,
    vault: vault(randomBytes(32).toString('base64')),
    partner,
    linkPartner: new MockWudiV2(store),
    publicOrigin: 'https://shop.invalid',
    mock: true,
    mixed: true,
  })
  const first = 'FIXTURE-VOUCHER-ONE',
    second = 'FIXTURE-VOUCHER-TWO'
  partner.seed(first, 'success', 'gpt')
  const request = {
    reference: 'shop:1:order:17',
    payload: [first, second].join('\n'),
    quantity: 2,
    metadata: { order_id: 17, order_no: 'SIMULATED-17', product_id: 30, sku_id: 30, product_name: 'Plus' },
  }
  const details = (firstSite) =>
    ['卡密：' + second + ' | 兑换站：wudi.cdk.bar', '上游兑换站域名：' + firstSite + '\n卡密：' + first].join(
      '\n\n',
    )
  assert.throws(() => service.deliver(request), { code: 'CARD_ROUTE_REVIEW' })
  const issued = service.deliver({ ...request, source_order_payload: details('https://cdk.bar/') })
  assert.deepEqual(service.deliver(request), issued)
  for (const [i, domain, provider] of [
    [0, 'cdk.bar', 'legacy'],
    [1, 'wudi.cdk.bar', 'wudi'],
  ]) {
    const code = issued.cards[i].code
    const card = service.card(code)
    const info = service.management.row(card)
    assert.equal(info.source_site, domain)
    assert.equal(info.provider_basis, 'order_detail')
    assert.equal((await service.preview(code, 'fixture-source-browser-device')).provider, provider)
  }
  assert.throws(() => service.deliver({ ...request, source_order_payload: details('wudi.cdk.bar') }), {
    code: 'CARD_ROUTE_REVIEW',
  })
  assert.equal(store.get('SELECT COUNT(*) AS n FROM cards').n, 2)
  assert.equal(issued.payload.includes(first) || issued.payload.includes(second), false)
})
