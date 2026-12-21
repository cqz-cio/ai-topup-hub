import test from 'node:test';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { Store } from '../server/store.mjs';
import { vault,id } from '../server/security.mjs';
import { MockPartner } from '../server/mock.mjs';
import { RedemptionService } from '../server/service.mjs';
import { WudiV2 } from '../server/wudi-v2.mjs';
function fixture(t,provider='wudi') {
 const store=new Store(':memory:'),crypt=vault(randomBytes(32).toString('base64')),legacy=new MockPartner(store),calls=[];
 const partner=new WudiV2({key:'wpk_fixture_only_not_real_credential',fetchImpl:async(url)=>{calls.push(url);return Response.json({ok:true,order:{id:'fixture-remote',status:'expired'}},{status:200});}});
 const service=new RedemptionService({store,vault:crypt,partner:legacy,linkPartner:partner,publicOrigin:'https://example.test',mock:true});
 legacy.seed('SOURCE-FIXTURE-123456');const card=service.issue([{reference:'manual:wudi:fixture',source_code:'SOURCE-FIXTURE-123456',provider}])[0];
 const manager=service.management,links=service.links;
 const apply=(status='used')=>manager.manual.apply({card_id:card.id,status,confirmed:true,reason:'人工核验测试',request_id:id(),expected_state:manager.manual.controls(manager.card(card.id)).expected_state},'shop-admin:42');
 const link=(state,data={})=>{const rowID=id();store.run('INSERT INTO partner_redemptions(id,card_id,sequence,device_hash,request_id,key_hash,state,data_enc,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)',rowID,card.id,1,crypt.hash('device','fixture-device'),id(),links.keyHash,state,crypt.encrypt(JSON.stringify(data)),Date.now(),Date.now());store.run("UPDATE cards SET status='processing' WHERE id=?",card.id);return links.latest(card.id);};
 t.after(()=>store.close());return {store,crypt,service,manager,links,card,calls,apply,link};
}
test('manual unused has consistent Wudi lists/counts without inventing upstream proof',t=>{
 const f=fixture(t);assert.equal(f.manager.list().counts.unknown,1);f.apply('unused');
 assert.equal(f.manager.list({status:'unused'}).total,1);assert.equal(f.manager.list({status:'unknown'}).total,0);
 assert.equal(f.manager.list().counts.unused,1);assert.equal(f.manager.row(f.manager.card(f.card.id)).upstream,null);assert.equal(f.calls.length,0);
});
test('uncreated pending legacy link is terminalized with its evidence preserved',async t=>{
 const f=fixture(t,'legacy');await f.service.preview(f.card.code,'fixture-device');const old=f.store.get('SELECT * FROM attempts');
 f.link('link_pending',{query_error:'old card absent'});f.apply();await f.links.reconcile();
 assert.equal(f.links.latest(f.card.id).state,'card_unavailable');assert.equal(f.manager.card(f.card.id).status,'completed');
 assert.deepEqual(f.store.get('SELECT * FROM attempts'),old);assert.equal(f.calls.length,0);
 await assert.rejects(f.links.prepare(f.card.code,'fixture-device'),{code:'CARD_IN_USE'});
});
test('active upstream links and in-flight synchronizations cannot be manually overwritten',t=>{
 for(const state of ['awaiting_customer','queued','running','uncertain','retryable_no_task']) {
  const f=fixture(t);f.link(state,{id:'fixture-remote',protocol:2});assert.throws(()=>f.apply(),{code:'MANUAL_STATUS_BLOCKED'});
 }
 const f=fixture(t),row=f.link('link_pending');f.links.jobs.set(row.id,Promise.resolve(row));assert.throws(()=>f.apply(),{code:'MANUAL_STATUS_BLOCKED'});
});
test('manual used on an expired link blocks retry and survives forced status sync',async t=>{
 const f=fixture(t),row=f.link('expired',{id:'fixture-remote',protocol:2});f.apply();
 assert.equal(f.links.view(row).can_retry,false);
 await assert.rejects(f.links.prepare(f.card.code,'fixture-device',{retry:true}),{code:'CARD_IN_USE'});
 assert.equal(f.calls.length,0);await f.links.sync(row,true);
 assert.equal(f.manager.card(f.card.id).status,'completed');assert.equal(f.manager.list({status:'used'}).total,1);
 assert.equal(f.store.get('SELECT count(*) n FROM partner_redemptions').n,1);
});
