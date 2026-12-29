import test from 'node:test'
import assert from 'node:assert/strict'
import { xRate, xMoney, xPeriod, parseXReport, xCoverage } from '../src/utils/xConversions.ts'

const sales = { orders: 3, payers: 2, gross_cents: 9500, refund_cents: 4200, net_cents: 5300 }
const flow = { ...sales, visitors: 4, registered: 3, viewed: 3, mature: 2, mature_paid: 1, placement: 'bio' }
const stamp = (date: string) => Date.parse(date + 'T00:00:00+08:00') / 1000
const r = {
  account_signups: 3, accounts: sales, total: { ...flow, placement: 'total' }, rows: [flow],
  from: stamp('2026-12-23'), until_exclusive: stamp('2026-12-30'), coverage_since: stamp('2026-12-25'), as_of: stamp('2026-12-31'),
}
test('mature-only ratio, exact cent display and UTC+8 midnight', () => {
  assert.equal(xRate(flow), '50.0%')
  assert.equal(xRate({ mature: 0, mature_paid: 0 }), '—')
  assert.equal(xRate({ mature: 3, mature_paid: 0 }), '0.0%')
  assert.equal(xMoney(200001), '¥2,000.01')
  assert.deepEqual(xPeriod(7, new Date('2026-12-28T16:00:00Z')), { from: '2026-12-23', to: '2026-12-29' })
  assert.deepEqual(xPeriod(-1, new Date('2026-12-28T16:00:00Z')), { from: '2026-12-28', to: '2026-12-28' })
})
test('distinguishes coverage boundaries from empty activity', () => {
  assert.equal(xCoverage(r), 'partial')
  assert.equal(xCoverage({ ...r, coverage_since: r.from }), 'full')
  assert.equal(xCoverage({ ...r, coverage_since: r.until_exclusive }), 'none')
})
test('rejects stale, inconsistent and unlabelled reports', () => {
  const parse = (data: unknown) => parseXReport(data, '2026-12-23', '2026-12-29')
  assert.equal(parse(r), r)
  for (const wrong of [null, {}, { ...r, from: 0 }, { ...r, accounts: { ...sales, net_cents: 9900 } },
    { ...r, rows: [{ ...flow, placement: 'private' }] }, { ...r, rows: [{ ...flow, mature_paid: 3 }] }]) {
    assert.throws(() => parse(wrong))
  }
})
