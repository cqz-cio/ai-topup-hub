import { test } from 'node:test'
import assert from 'node:assert/strict'
import { offerDeadline } from '../src/utils/timedOffer.ts'

test('new arrivals use the original server interval when the card is remounted', () => {
  const arrival = { server_time: '2026-12-18T09:47:11+08:00', ends_at: '2026-12-25T01:47:11Z' }
  const end = offerDeadline(arrival, 1000)
  assert.equal(end, 1000 + 7 * 86400000)
  assert.equal(offerDeadline(arrival, 800000), end)
  assert.equal(offerDeadline({ ...arrival, server_time: arrival.ends_at }, 500), 500)
  assert.equal(offerDeadline({ ...arrival, server_time: 'invalid' }, 500), 0)
})
