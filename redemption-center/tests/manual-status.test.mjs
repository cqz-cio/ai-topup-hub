import test from 'node:test';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { Store } from '../server/store.mjs';
import { vault,id } from '../server/security.mjs';
import { MockPartner } from '../server/mock.mjs';
import { RedemptionService } from '../server/service.mjs';
import { makeServer } from '../server/http.mjs';

const actor='shop-admin:42',device='fixture-device-abcdefghijklmnop';
function fixture(t) {
  const store=new Store(':memory:'),crypt=vault(randomBytes(32).toString('base64')),partner=new MockPartner(store);
  const service=new RedemptionService({store,vault:crypt,partner,publicOrigin:'https://example.test',mock:true});
  const source='SOURCE-FIXTURE-12345678';partner.seed(source);
  const card=service.issue([{reference:'fixture:manual:1',source_code:source}])[0];
  t.after(()=>store.close());const manager=service.management;
  const input=(status='used')=>({card_id:card.id,request_id:id(),status,reason:'已核对上游结果',confirmed:true,expected_state:manager.manual.controls(manager.card(card.id)).expected_state});
  return {store,crypt,partner,service,manager,card,source,input};
}

test('manual used status is audited and encrypted without replacing upstream evidence or sending a request',t=>{
  const f=fixture(t),snapshot={status:'unused',used:false,can_resubmit:true};
  f.manager.saveSnapshot(f.manager.card(f.card.id),snapshot);
  const before=f.manager.card(f.card.id),input=f.input(),result=f.manager.manual.apply(input,actor);
  assert.equal(result.card.status,'used');assert.deepEqual(result.card.upstream,snapshot);assert.equal(result.review.reason,input.reason);
  const stored=f.store.get('SELECT * FROM card_manual_reviews');assert.ok(!JSON.stringify(stored).includes(input.reason));
  assert.equal(stored.actor,actor);assert.equal(stored.previous_status,'ready');assert.equal(result.card.manual_review.status,'used');assert.equal(result.card.manual_review.reason,undefined);
  assert.equal(f.manager.card(f.card.id).upstream_checked_at,before.upstream_checked_at);assert.equal(f.partner.calls.length,0);
  assert.equal(f.store.get("SELECT count(*) n FROM audit WHERE action='manual_status_used'").n,1);
});

test('manual request retries are idempotent but changing actor, target or reason is rejected',t=>{
  const f=fixture(t),input=f.input();f.manager.manual.apply(input,actor);
  assert.equal(f.manager.manual.apply({...input,expected_state:'new-token-after-response-loss'.repeat(2)},actor).review.id,input.request_id);
  for(const change of [{reason:'different'}, {status:'invalid'}])assert.throws(()=>f.manager.manual.apply({...input,...change},actor),{code:'OPERATION_CONFLICT'});
  assert.throws(()=>f.manager.manual.apply(input,'shop-admin:43'),{code:'OPERATION_CONFLICT'});
  assert.equal(f.store.get('SELECT count(*) n FROM card_manual_reviews').n,1);
});

test('confirmation, bounded explanation, valid state, state token and trusted actor are required',t=>{
  const f=fixture(t);
  for(const change of [{confirmed:false},{reason:' '},{reason:'x'.repeat(501)},{status:'completed'},{expected_state:''},{request_id:'bad'}])
    assert.throws(()=>f.manager.manual.apply({...f.input(),...change},actor),{code:'MANUAL_CONFIRM_REQUIRED'});
  assert.throws(()=>f.manager.manual.apply(f.input(),'client:42'),{code:'ACTOR_REQUIRED'});
  assert.equal(f.store.get('SELECT count(*) n FROM card_manual_reviews').n,0);
});

test('stale details and another operator cannot overwrite newer state',t=>{
  const f=fixture(t),first=f.input('invalid'),stale=f.input('used');f.manager.manual.apply(first,actor);
  assert.throws(()=>f.manager.manual.apply(stale,'shop-admin:43'),{code:'MANUAL_STATE_CHANGED'});
  assert.equal(f.manager.card(f.card.id).status,'invalid');
});

test('used, revoked, disabled and submitted cards cannot be restored to unused',async t=>{
  for(const status of ['completed','revoked','revoking','disabled','processing','failed']) {
    const f=fixture(t);f.store.run('UPDATE cards SET status=?',status);
    assert.throws(()=>f.manager.manual.apply(f.input('unused'),actor),{code:'MANUAL_STATUS_BLOCKED'});
  }
  const f=fixture(t);await f.service.preview(f.card.code,device);f.store.run("UPDATE attempts SET submitted_at=1,state='uncertain'");
  for(const target of ['used','unused','invalid'])assert.throws(()=>f.manager.manual.apply(f.input(target),actor),{code:'MANUAL_STATUS_BLOCKED'});
});

test('ongoing account check blocks manual changes and blocked attempt is never reactivated',async t=>{
  const f=fixture(t);await f.service.preview(f.card.code,device);f.store.run("UPDATE attempts SET state='checking'");
  assert.throws(()=>f.manager.manual.apply(f.input(),actor),{code:'MANUAL_STATUS_BLOCKED'});
  f.store.run("UPDATE attempts SET state='blocked'");f.manager.manual.apply(f.input('invalid'),actor);
  await assert.rejects(f.service.preview(f.card.code,device),{code:'CARD_INVALID'});
});

test('unused can correct a manual invalid mark only when there are no task records or used evidence',t=>{
  const f=fixture(t);f.manager.manual.apply(f.input('invalid'),actor);f.manager.manual.apply(f.input('unused'),actor);
  assert.equal(f.manager.card(f.card.id).status,'ready');assert.equal(f.manager.manual.history(f.card.id).length,2);
  const g=fixture(t);g.manager.saveSnapshot(g.manager.card(g.card.id),{status:'used',used:true,can_resubmit:false});
  assert.throws(()=>g.manager.manual.apply(g.input('unused'),actor),{code:'MANUAL_STATUS_BLOCKED'});
});

test('automatic refresh preserves manual used/invalid while keeping automatic snapshots separate',async t=>{
  for(const state of ['used','invalid']) {
    const f=fixture(t);f.manager.manual.apply(f.input(state),actor);
    const row=await f.manager.refresh(f.card.id);assert.equal(row.status,state);assert.equal(row.manual_review.status,state);assert.equal(row.upstream.status,'unused');
  }
});

test('in-flight automatic lookup cannot overwrite a manual terminal state',async t=>{
  const f=fixture(t);let release;f.partner.call=()=>new Promise(resolve=>release=resolve);
  const pending=f.manager.refresh(f.card.id);f.manager.manual.apply(f.input('invalid'),actor);
  release({cdk_code:f.source,status:'used',used:true,can_resubmit:false});await pending;
  assert.equal(f.manager.card(f.card.id).status,'invalid');assert.equal(f.manager.snapshot(f.manager.card(f.card.id)).used,true);
});

test('later automatic use supersedes manual unused but retains the manual history',async t=>{
  const f=fixture(t);f.manager.manual.apply(f.input('unused'),actor);f.store.run("UPDATE mock_tasks SET status='completed'");
  assert.equal((await f.manager.refresh(f.card.id)).status,'used');assert.equal(f.manager.manual.history(f.card.id)[0].status,'unused');
});

test('manual decisions survive service recreation and do not reveal private notes in list responses',t=>{
  const f=fixture(t);f.manager.manual.apply(f.input(),actor);
  const service=new RedemptionService({store:f.store,vault:f.crypt,partner:f.partner,publicOrigin:'https://example.test',mock:true});
  assert.equal(service.management.list({status:'used'}).total,1);
  assert.ok(!JSON.stringify(service.management.list()).includes('已核对上游结果'));
  assert.equal(service.management.detail(f.card.id,actor).manual_history[0].reason,'已核对上游结果');
});

test('manual management HTTP requires its dedicated token and returns only masked cards',async t=>{
  const f=fixture(t),config={mode:'live',publicOrigin:'https://example.test',managementToken:'management-'.repeat(4),integrationToken:'integration-'.repeat(4),adminToken:'admin-'.repeat(8)};
  const server=makeServer({service:f.service,config,staticDir:'.'});await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  try {
    const url=`http://127.0.0.1:${server.address().port}/api/management/manual-status`,input={...f.input(),actor};
    for(const token of ['',config.adminToken,config.integrationToken]) {
      const r=await fetch(url,{method:'POST',signal:AbortSignal.timeout(3000),headers:{Authorization:'Bearer '+token,'Content-Type':'application/json'},body:JSON.stringify(input)});assert.equal(r.status,401);
    }
    const r=await fetch(url,{method:'POST',signal:AbortSignal.timeout(3000),headers:{Authorization:'Bearer '+config.managementToken,'Content-Type':'application/json'},body:JSON.stringify(input)});
    assert.equal(r.status,200);assert.match(r.headers.get('cache-control'),/no-store/);const body=await r.text();assert.ok(!body.includes(f.source));assert.ok(!body.includes(f.card.code));assert.equal(JSON.parse(body).data.card.status,'used');
  }finally{await new Promise(resolve=>server.close(resolve));}
});
