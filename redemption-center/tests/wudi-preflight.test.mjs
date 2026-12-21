import test from 'node:test';
import assert from 'node:assert/strict';
import { WudiV2 } from '../server/wudi-v2.mjs';

const key = 'wpk_test_not_a_live_credential_01234';
const card = 'FAKE-CARD-DO-NOT-LOG';
const session = {user: {email: 'example@example.invalid'}, accessToken: 'fake-access-token-only'};
const order = 'order-123';
const ready = {ok: true, status: 'ready', expiresAt: '2099-01-01T00:00:00Z'};

function mock(...responses) {
  const calls = [], events = [];
  const api = new WudiV2({
    key, onPreflightIssue: event => events.push(event),
    fetchImpl: async (url, init) => {
      calls.push({operation: new URL(url).pathname.split('/v1/')[1], body: JSON.parse(init.body)});
      const value = responses.shift();
      if (value === undefined) throw Error('Unexpected request');
      return value instanceof Response ? value : Response.json(value);
    }
  });
  return {api, calls, events, check: () => api.accountCheck(order, card, session)};
}

for (const id of ['normal-id', '-A0_b', '_Ab-1', 187, '00081', 'a'.repeat(256)]) {
  test('preflight identifiers round-trip unchanged: ' + String(id).slice(0, 10), async () => {
    const f = mock({ok:true, status:'queued', id}, {...ready, id}, {ok:true, id:order, status:'queued'});
    const first = await f.check();
    const final = await f.api.accountStatus(order, first.id);
    assert.equal(final.id, id);
    await f.api.redeem(order, card, session, final.id);
    assert.deepEqual(f.calls.map(c => c.operation), ['account-check','account-check/status','redeem']);
    for (const {body} of f.calls.slice(1)) {
      assert.equal(body.id, order);
      assert.equal(body.preflight_id, id);
    }
    assert.deepEqual(f.calls[2].body.session, session);
    assert.deepEqual(f.events, []);
  });
}

test('only explicit unambiguous preflight fields identify a check', async () => {
  for (const field of ['preflight_id', 'preflightId']) {
    const f = mock({...ready, [field]:'_actual'});
    assert.equal((await f.check()).id, '_actual');
  }
  for (const record of [
    {id:'first', preflight_id:'other'}, {preflight_id:'first', preflightId:'other'},
    {id:12, preflight_id:'12'}, {order_id:'irrelevant'}, {id:null, preflight_id:'second'}
  ]) {
    const f = mock({...ready, ...record});
    await assert.rejects(f.check, {code:'UPSTREAM_RESPONSE',status:502});
    assert.equal(f.calls.length,1);
  }
});

test('malformed IDs cannot authorize, start polling, or reach the redemption endpoint', async () => {
  for (const id of [null,undefined,'',' a','a b','a\n','a/b','a?','a'.repeat(257),{},['abc'],true,-1,0,1.5,2**53]) {
    for (const status of ['queued','running','ready']) {
      const f = mock({ok:true, status, id});
      await assert.rejects(f.check, {code:'UPSTREAM_RESPONSE'});
      await assert.rejects(async () => f.api.accountStatus(order,id), {code:'UPSTREAM_RESPONSE'});
      await assert.rejects(async () => f.api.redeem(order,card,session,id), {code:'UPSTREAM_RESPONSE'});
      assert.equal(f.calls.length, 1);
    }
  }
});

test('business failures without a handle retain their cause, never a confirmation', async () => {
  for (const code of ['SESSION_INVALID','PLUS_PROMO_INELIGIBLE','ACCOUNT_PLAN_INCOMPATIBLE','ACCOUNT_CHECK_TIMEOUT']) {
    const f = mock({ok:true,status:'failed',code,message:'not eligible',subscription:{email:session.user.email}});
    const result = await f.check();
    assert.equal(result.status, 'failed');
    assert.equal(result.code, code);
    assert.equal(result.id, null);
    assert.equal(result.subscription, null);
    assert.equal(f.events[0].reason, 'failed_without_id');
    assert.equal(f.events[0].code, code);
    assert.equal(f.calls.length,1);
  }
});

test('ready with an explicit rejection cannot be exchanged for a ticket', async () => {
  const f=mock({...ready,id:'_preflight',code:'SESSION_INVALID'});
  await assert.rejects(f.check,{code:'UPSTREAM_RESPONSE',status:502});
  assert.equal(f.events[0].reason,'conflicting_status');
  assert.equal(f.calls.length,1);
});

test('a poll cannot switch checks, and a ready result cannot borrow a missing ID', async () => {
  for (const record of [{...ready,id:'another'}, {...ready,id:42}, {...ready}, {ok:true,status:'failed',id:'another'}]) {
    const f = mock(record);
    await assert.rejects(f.api.accountStatus(order,'42'), {code:'UPSTREAM_RESPONSE'});
    assert.equal(f.calls.length,1);
  }
  const f = mock({ok:true,status:'failed',code:'ACCOUNT_CHECK_TIMEOUT'});
  assert.equal((await f.api.accountStatus(order,'42')).code,'ACCOUNT_CHECK_TIMEOUT');
});

test('outside preflight, order and subscription identifiers retain their original limits', async () => {
  for (const id of ['_broken','-broken',187]) {
    const f = mock({ok:true,id,status:'queued'});
    await assert.rejects(async () => f.api.accountCheck(id, card, session), {code:'UPSTREAM_RESPONSE'});
    await assert.rejects(async () => f.api.accountStatus(id,'valid'), {code:'UPSTREAM_RESPONSE'});
    await assert.rejects(async () => f.api.redeem(id,card,session,'valid'), {code:'UPSTREAM_RESPONSE'});
    assert.equal(f.calls.length,0);
    await assert.rejects(f.api.querySubscription(session), {code:'UPSTREAM_RESPONSE'});
  }
});

test('provider failure, broken data and local validation are distinguishable without logging raw input', async () => {
  const canary = 'VERY_PRIVATE_VALUE';
  const note = [canary, key, card, session.user.email, session.accessToken, order].join(' ');
  const f = mock(
    Response.json({ok:false,code:'UPSTREAM_RESPONSE',message:note}, {status:502}),
    {...ready,id:note}, new Response('not JSON '+note),
    {ok:false,code:canary,message:note},
    {ok:true,id:canary,status:canary}
  );
  await assert.rejects(f.check, {code:'ACCOUNT_CHECK_UNAVAILABLE',status:502});
  await assert.rejects(f.check, {code:'UPSTREAM_RESPONSE'});
  await assert.rejects(f.check, {code:'SERVICE_UNAVAILABLE'});
  await assert.rejects(f.check);
  await assert.rejects(f.api.accountStatus(order,'check-secret'), {code:'UPSTREAM_RESPONSE'});
  assert.deepEqual(f.events.map(e=>e.reason), ['provider_error','invalid_id','invalid_json','provider_error','invalid_status']);
  assert.equal(f.events[0].http,502);
  assert.equal(f.events[0].code,'UPSTREAM_RESPONSE');
  assert.equal(f.events[4].operation,'account-check/status');
  assert.equal(f.calls.length,5);
  for (const value of [...note.split(' '),'check-secret']) assert.ok(!JSON.stringify(f.events).includes(value));
});
