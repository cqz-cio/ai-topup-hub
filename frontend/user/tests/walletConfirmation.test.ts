import test from 'node:test'
import assert from 'node:assert/strict'
import { payWithConfirmation } from '../src/utils/walletConfirmation.ts'
import { discardLegacyBearer, forgetSession, readSession, saveSession } from '../src/utils/browserSession.ts'

const quote = { order_no: 'TEST001', amount: '10.00', currency: 'CNY', ticket: 'synthetic-confirmation' }
const reply = (data: any) => ({ data: { data } })

test('combined checkout retries only the original order after confirmation', async () => {
  const events: string[] = []
  const paid = await payWithConfirmation(async () => { events.push('create'); return reply({ wallet_confirmation: quote }) },
    async request => { assert.deepEqual(request, quote); events.push('confirmed') },
    async no => { events.push('pay ' + no); return reply({ order_paid: true }) },
    no => events.push('remember ' + no))
  assert.deepEqual(events, ['create', 'remember TEST001', 'confirmed', 'pay TEST001'])
  assert.equal(paid.data.data.order_no, quote.order_no)
})

test('cancelling a separate payment stops its retry and retains the pending order', async () => {
  let saved = ''
  await assert.rejects(payWithConfirmation(async () => { throw Object.assign(new Error('required'), { data: { wallet_confirmation: quote } }) },
    async () => { throw new Error('cancelled') }, async () => assert.fail('retried a cancelled debit'), no => { saved = no }), /cancelled/)
  assert.equal(saved, quote.order_no)
})

test('ordinary payments pass through without requesting a code', async () => {
  const original = reply({ order_paid: true })
  assert.equal(await payWithConfirmation(async () => original, async () => assert.fail(), async () => assert.fail()), original)
})

test('upgrade discards the saved bearer and only persists a CSRF value after login', () => {
  const values = new Map([['user_token','old-test-bearer'],['user_profile','{}']])
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (k:string) => values.get(k) ?? null, setItem: (k:string,v:string) => values.set(k,v), removeItem: (k:string) => values.delete(k),
  }})
  try {
    discardLegacyBearer()
    assert.equal(values.size, 0)
    saveSession('test-csrf')
    assert.equal(readSession(), 'test-csrf')
    assert.deepEqual([...values.keys()], ['user_session_csrf'])
    forgetSession()
    assert.equal(readSession(), '')
  } finally { Reflect.deleteProperty(globalThis, 'localStorage') }
})
