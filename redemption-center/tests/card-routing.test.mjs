import test from 'node:test';
import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Store } from '../server/store.mjs';
import { vault, Problem } from '../server/security.mjs';
import { RedemptionService } from '../server/service.mjs';
import { MockPartner } from '../server/mock.mjs';
import { MockWudiV2 } from '../server/mock-wudi-v2.mjs';
import { parseDelivery } from '../server/delivery.mjs';
import { responseFeedback } from '../src/feedback.js';
import { makeServer } from '../server/http.mjs';
import { backfillCardRoutes } from '../scripts/backfill-card-routes.mjs';

const old='SHARED-TEST-ONE', newer='SHARED-TEST-TWO';
const origin='https://checkout.example.invalid', actor='shop-admin:21', device='local-device-one';
const proof=JSON.stringify({demo:true,email:'fixture@example.invalid',user:{email:'fixture@example.invalid'},sessionToken:'synthetic-fixture-only'});
const mixedDelivery={reference:'shop:2:order:41',quantity:2,payload:'卡密：'+old+'\n兑换站：cdk.bar\n\n卡密cdk：'+newer+'\n兑换站：https://wudi.cdk.bar/'};

function fixture(t, options={}) {
  const store=new Store(':memory:'),crypt=vault(randomBytes(32).toString('base64'));
  const legacy=new MockPartner(store), wudi=new MockWudiV2(store);
  legacy.seed(old);
  const log=[], wrong=[], orders=new Map(), down=new Set(), lose=new Set(), charged=new Set();
  const legacyCall=legacy.call.bind(legacy);
  legacy.call=async(op,body,identity,other)=>{
    const sources=body.codes || [body.code || store.get('SELECT code FROM mock_tasks WHERE token=?',body.token||body.redemption_token||'')?.code];
    log.push({site:'legacy',op,sources,request:body.client_request_id});
    if(sources.includes(newer))wrong.push(op);
    if(down.has('legacy'))throw new Problem('UPSTREAM_NETWORK','模拟维护',503);
    const result=await legacyCall(op,body,identity,other);
    if(op==='redeem' && lose.has('legacy'))throw new Error('mock lost response after acceptance');
    return result;
  };
  const wudiFetch=wudi.fetchImpl;
  wudi.fetchImpl=async(url,opts)=>{
    const path=new URL(url).pathname;
    const op=path==='/api/status'?'card-status':path.slice('/api/partner/v1/'.length);
    const body=JSON.parse(opts.body), source=body.code||orders.get(body.id);
    log.push({site:'wudi',op,sources:[source],request:body.client_request_id});
    if(source===old)wrong.push(op);
    if(down.has('wudi'))throw new Error('mock station offline');
    if(op==='card-status')return Response.json({ok:true,card:{code:body.code,status:charged.has(source)?'used':'unused'},redemption:null});
    const res=await wudiFetch(url,opts);
    if(op==='preview')orders.set((await res.clone().json()).id,source);
    if(op==='redeem' && res.ok) {
      charged.add(source);
      if(lose.has('wudi'))throw new Error('mock lost response after acceptance');
    }
    return res;
  };
  const restart=()=>new RedemptionService({store,vault:crypt,partner:legacy,linkPartner:wudi,publicOrigin:origin,mock:true,mixed:true,...options});
  const f={store,crypt,legacy,wudi,log,wrong,down,lose,charged,restart,service:restart()};
  t.after(()=>{try{assert.deepEqual(wrong,[],'wrong-station network calls');}finally{store.close();}});
  return f;
}
function issued(f) {
  const result=f.service.deliver(mixedDelivery);
  assert.deepEqual(f.service.deliver(mixedDelivery),result);
  assert.ok(!result.payload.includes(old) && !result.payload.includes(newer));
  assert.equal(f.log.length,0);
  return result.cards.map(row=>({...row,id:f.service.card(row.code).id}));
}
async function httpFixture(t,f) {
  const config={mode:'mock',publicOrigin:origin,examples:[],integrationToken:'integration-test-token',managementToken:'management-test-token'};
  const server=makeServer({service:f.service,config,staticDir:'.'});
  await new Promise(r=>server.listen(0,'127.0.0.1',r));
  t.after(()=>new Promise(r=>server.close(r)));
  let cookie='';
  return async(path,body,expected=200)=>{
    const priv=path.startsWith('integration/')?config.integrationToken:path.startsWith('management/')?config.managementToken:null;
    const res=await fetch('http://127.0.0.1:'+server.address().port+'/api/'+path,{method:'POST',headers:{
      'Content-Type':'application/json',...(priv?{Authorization:'Bearer '+priv}:{Origin:origin,'X-Pai-Request':'1',Cookie:cookie})},body:JSON.stringify(body)});
    if(res.headers.get('set-cookie'))cookie=res.headers.get('set-cookie').split(';')[0];
    const out=await res.json();
    assert.equal(res.status,expected,path+' '+JSON.stringify(out.error));
    return expected===200?out.data:out.error;
  };
}
const count=(f,site,op)=>f.log.filter(x=>x.site===site&&x.op===op).length;

test('trusted site assignment covers shared, header, footer, per-card and account bundles',()=>{
  const A='兑换地址：https://cdk.bar/recharge', B='充值链接：https://wudi.cdk.bar/';
  for(const [lines,providers] of [
    [[old,newer,A],['legacy','legacy']], [[B,old,newer],['wudi','wudi']],
    [[A,old,B,newer],['legacy','wudi']], [[old,A,newer,B],['legacy','wudi']],
    [[old,A,'',B,newer],['legacy','wudi']], [[old,A,'',newer,B],['legacy','wudi']],
    [['卡密：'+old+' | '+A, 'CDK：'+newer+'；'+B],['legacy','wudi']],
    [[A+' | CDK：'+old, B+' 卡密：'+newer],['legacy','wudi']],
    [[old,A,'',newer],['legacy','']],
    [['邮箱号：fixture@example.invalid 邮箱密码：example 密钥2fa：TESTSEED 密钥2fa在线获取：https://fixture.invalid/2fa 兑换卡密：'+old,A],['legacy']],
  ])assert.deepEqual(parseDelivery(lines.join('\n'),providers.length).map(x=>x.provider),providers);
  for(const lines of [[A,old,newer,B],[A,B,old,newer],[old,'兑换站：https://cdk.bar.supplier.invalid'],[old,'兑换站：https://cdk.bar@other.invalid'],[old,'兑换站：http://cdk.bar']]) {
    assert.throws(()=>parseDelivery(lines.join('\n'),lines.includes(newer)?2:1),{code:'CARD_ROUTE_REVIEW'});
  }
});

test('missing and contradictory ownership holds the whole delivery; explicit unique formats only',t=>{
  const f=fixture(t,{prefixes:{legacy:['KNOWN-OLD-'],wudi:['KNOWN-NEW-']}});
  for(const payload of [old,'KNOWN-OLD-123\n兑换站：wudi.cdk.bar',old+'\n兑换站：https://unknown.invalid']) {
    assert.throws(()=>f.service.deliver({reference:'x',payload,quantity:1}),{code:'CARD_ROUTE_REVIEW'});
  }
  assert.equal(f.store.get('SELECT count(*) n FROM cards').n,0);
  const rows=f.service.deliver({reference:'format',quantity:2,payload:'KNOWN-OLD-123\nKNOWN-NEW-456'}).cards;
  assert.deepEqual(rows.map(row=>f.service.card(row.code).source_provider),['legacy','wudi']);
  assert.equal(f.service.card(rows[0].code).provider_basis,'format');
  assert.throws(()=>f.service.issue([{reference:'format:1',source_code:'KNOWN-OLD-123',provider:'wudi'}]),{code:'CARD_ROUTE_REVIEW'});
  assert.equal(f.log.length,0);
});

test('mixed delivery via real HTTP, per-card check/confirm/order list, batch order and parallel double-click',async t=>{
  const f=fixture(t),post=await httpFixture(t,f);
  const output=await post('integration/deliver',mixedDelivery);
  assert.deepEqual(await post('integration/deliver',mixedDelivery),output);
  const [a,b]=output.cards.map(row=>({...row,id:f.service.card(row.code).id}));
  assert.equal(f.log.length,0);
  for(const card of [a,b])await post('management/check',{actor,card_id:card.id});
  const batch=await post('lookup-batch',{codes:[b.code,a.code]});
  assert.deepEqual(batch.results.map(x=>[x.row,x.code,x.status]),[[1,b.code,'unused'],[2,a.code,'unused']]);
  const legacy=await post('partner-link',{code:a.code}), wudi=await post('partner-link',{code:b.code});
  assert.deepEqual([legacy.provider,wudi.provider],['legacy','wudi']);
  const ac=await post('preflight',{attempt_id:legacy.attempt_id,session:proof,include_billing:false});
  const bc=await post('partner-check',{code:b.code,attempt_id:wudi.attempt_id,session:proof,acknowledged:true});
  const oldBody={attempt_id:legacy.attempt_id,confirmation:ac.confirmation,confirmed:true};
  const newBody={code:b.code,attempt_id:wudi.attempt_id,confirmation:bc.confirmation,confirmed:true};
  await Promise.all([post('redeem',oldBody),post('redeem',oldBody),post('partner-confirm',newBody),post('partner-confirm',newBody)]);
  assert.equal(count(f,'legacy','redeem'),1);assert.equal(count(f,'wudi','redeem'),1);
  assert.equal((await post('result-by-code',{code:a.code})).provider,'legacy');
  assert.equal((await post('result-by-code',{code:b.code})).provider,'wudi');
  for(const [card,provider] of [[a,'legacy'],[b,'wudi']]) {
    const list=await post('partner-orders',{code:card.code}); assert.equal(list.orders[0].provider,provider);
  }
  await post('partner-check',{code:a.code,attempt_id:wudi.attempt_id,session:proof,acknowledged:true},409);
  await post('partner-retry',{code:a.code,confirmed:true},409);
  assert.equal(count(f,'legacy','redeem')+count(f,'wudi','redeem'),2);
});

for(const offline of ['legacy','wudi'])test(offline+' maintenance isolates cards and preserves their original order',async t=>{
  const f=fixture(t),[a,b]=issued(f),s=f.service;
  f.down.add(offline);
  const results=await s.lookup([b.code,a.code],device);
  assert.deepEqual(results.map(x=>x.status),offline==='legacy'?['unused','unavailable']:['unavailable','unused']);
  const held=offline==='legacy'?a:b, healthy=offline==='legacy'?b:a;
  if(offline==='legacy')await assert.rejects(s.preview(held.code,device));
  else {const stopped=await s.preview(held.code,device);assert.ok(stopped.query_error);assert.equal(stopped.state,'link_pending');}
  await assert.rejects(s.management.refresh(held.id,actor),{code:'CHECK_UNAVAILABLE'});
  const ok=await s.preview(healthy.code,device);
  if(offline==='wudi') {
    const check=await s.preflight(ok.attempt_id,proof,device);await s.redeem(ok.attempt_id,check.confirmation,true,device);
  } else {
    const input={code:healthy.code,attempt_id:ok.attempt_id,session:proof,acknowledged:true};
    const check=await s.links.check(input,device);await s.links.confirm({...input,confirmation:check.confirmation,confirmed:true},device);
  }
  assert.equal(count(f,offline,'redeem'),0);
  assert.equal(count(f,offline==='legacy'?'wudi':'legacy','redeem'),1);
  const idBefore=offline==='wudi'?s.links.latest(held.id).request_id:f.store.get('SELECT request_id FROM attempts WHERE card_id=?',held.id).request_id;
  f.down.clear();f.store.run('UPDATE partner_redemptions SET next_poll=0');
  const resumed=await s.preview(held.code,device);
  assert.equal(resumed.provider,offline);
  const idAfter=offline==='wudi'?s.links.latest(held.id).request_id:f.store.get('SELECT request_id FROM attempts WHERE card_id=?',held.id).request_id;
  assert.equal(idAfter,idBefore);
  assert.equal(s.card(held.code).source_provider,offline);
});

test('both stations accept a charge then lose its response; restart, polling and replay submit no second charge',async t=>{
  const f=fixture(t),[a,b]=issued(f),s=f.service;
  f.lose.add('legacy');f.lose.add('wudi');
  const pa=await s.preview(a.code,device),pb=await s.preview(b.code,device);
  const ac=await s.preflight(pa.attempt_id,proof,device);
  const input={code:b.code,attempt_id:pb.attempt_id,acknowledged:true,session:proof};
  const bc=await s.links.check(input,device), confirm={...input,confirmed:true,confirmation:bc.confirmation};
  assert.equal((await s.redeem(pa.attempt_id,ac.confirmation,true,device)).state,'uncertain');
  await s.links.confirm(confirm,device);
  const after=f.restart();
  await after.redeem(pa.attempt_id,ac.confirmation,true,device);await after.links.confirm(confirm,device);
  await after.reconcile();await after.recover(a.code,device);await after.recover(b.code,device);
  assert.equal(count(f,'legacy','redeem'),1);assert.equal(count(f,'wudi','redeem'),1);
  assert.equal(f.store.get('SELECT count(*) n FROM attempts').n,1);assert.equal(f.store.get('SELECT count(*) n FROM partner_redemptions').n,1);
  assert.deepEqual([...f.charged],[newer]);
});

test('independent handlers with two valid checks reserve the Wudi charge only once',async t=>{
  const f=fixture(t),[,b]=issued(f),first=f.service,second=f.restart();
  const order=await first.preview(b.code,device);
  const input={code:b.code,attempt_id:order.attempt_id,session:proof,acknowledged:true};
  const c1=await first.links.check(input,device),c2=await second.links.check(input,'second-device');
  await Promise.all([first.links.confirm({...input,confirmation:c1.confirmation,confirmed:true},device),
    second.links.confirm({...input,confirmation:c2.confirmation,confirmed:true},'second-device')]);
  assert.equal(count(f,'wudi','redeem'),1);assert.equal(count(f,'legacy','redeem'),0);
});

test('customer recovery checks the owning card service when Wudi has no partner order',async t=>{
  const f=fixture(t),[,b]=issued(f);
  f.charged.add(newer);
  const row=await f.service.recover(b.code,device);
  assert.equal(row.state,'used');assert.equal(row.submitted,false);
  assert.deepEqual(f.log.map(x=>[x.site,x.op]),[['wudi','lookup'],['wudi','card-status']]);
  assert.equal(f.store.get('SELECT count(*) n FROM partner_redemptions').n,0);
});

test('spent Wudi card with rejected order lookups stays pending across refresh, devices, batch and restart',async t=>{
  const f=fixture(t),[,card]=issued(f);
  f.charged.add(newer);
  f.wudi.lookup=f.wudi.orders=async()=>{throw new Problem('INVALID_REQUEST','模拟订单接口参数不匹配',400);};
  const post=await httpFixture(t,f);
  const first=await post('result-by-code',{code:card.code});
  const verify=row=>{
    assert.equal(row.state,'used');
    assert.equal(row.credit_pending,true);
    assert.match(row.message,/卡密已使用，到账待确认/);
    assert.equal(row.can_resubmit,false);
    assert.equal(row.can_retry,false);
  };
  verify(first);assert.equal(first.submitted,false);
  f.down.add('wudi');
  const next=f.restart();
  verify(await next.recover(card.code,'new-browser'));
  verify(next.results([card.code],device)[0]);
  const history=await next.orders({code:card.code},device);
  assert.deepEqual(history.orders,[]);
  verify(history.card_status);
  const batch=await next.lookup([card.code],device);
  assert.equal(batch[0].credit_pending,true);assert.equal(batch[0].can_resubmit,false);
  await assert.rejects(next.preview(card.code,device),{code:'CARD_IN_USE'});
  await assert.rejects(next.links.prepare(card.code,device,{retry:true}),{code:'CARD_IN_USE'});
  assert.equal(count(f,'wudi','preview')+count(f,'wudi','redeem')+count(f,'legacy','redeem'),0);
  f.wudi.lookup=async()=>({order:{id:'confirmed-test-order',status:'succeeded'}});
  assert.equal((await next.recover(card.code,device)).state,'succeeded');
});
test('spent legacy card invalidates an old confirmation and order lookup preserves verified outcomes',async t=>{
  const f=fixture(t),[card]=issued(f);
  const preview=await f.service.preview(card.code,device);
  const check=await f.service.preflight(preview.attempt_id,proof,device);
  let final;
  const original=f.legacy.call.bind(f.legacy);
  f.legacy.call=async(op,body,identity)=>{
    if(op==='lookup')return {cdk_code:old,used:true,status:'used',can_resubmit:false};
    if(op==='result-by-code'){if(final)return {status:final};throw new Problem('UPSTREAM_NOT_FOUND','示例无记录',404);}
    return original(op,body,identity);
  };
  const status=await f.service.recover(card.code,'other-browser');
  assert.equal(status.credit_pending,true);assert.match(status.message,/到账待确认/);
  const next=f.restart(),list=await next.orders({code:card.code},device);
  assert.deepEqual(list.orders,[]);assert.equal(list.card_status.credit_pending,true);
  assert.equal(next.results([card.code],device)[0].confirmation,null);
  await assert.rejects(next.redeem(preview.attempt_id,check.confirmation,true,device),{code:'CARD_IN_USE'});
  for(final of ['completed','declined']){
    assert.equal((await next.recover(card.code,device)).state,final);
    assert.equal((await next.orders({code:card.code},device)).orders[0].state,final);
  }
  assert.equal(count(f,'legacy','redeem'),0);
});
test('a recorded card use blocks a live Wudi confirmation and a stale no-task status',async t=>{
  const f=fixture(t),[,card]=issued(f),s=f.service,order=await s.preview(card.code,device);
  const input={code:card.code,attempt_id:order.attempt_id,session:proof,acknowledged:true};
  const ready=await s.links.check(input,device);
  f.charged.add(newer);await s.management.refresh(card.id,actor);
  const originally=f.wudi.status.bind(f.wudi);
  f.wudi.status=async id=>({...await originally(id),status:'retryable_no_task'});
  f.store.run('UPDATE partner_redemptions SET next_poll=0 WHERE id=?',order.attempt_id);
  const row=await s.recover(card.code,device);
  assert.equal(row.credit_pending,true);assert.equal(row.can_check,false);
  await assert.rejects(s.links.confirm({...input,confirmed:true,confirmation:ready.confirmation},device),{code:'CARD_IN_USE'});
  await s.reconcile();
  await assert.rejects(f.restart().links.prepare(card.code,device,{retry:true}),{code:'CARD_IN_USE'});
  assert.equal(count(f,'wudi','redeem'),0);
});
test('unavailable order lookup alone never marks a card as used or allows another charge',async t=>{
  const f=fixture(t),[,card]=issued(f);
  f.wudi.lookup=async()=>{throw new Problem('INVALID_REQUEST','模拟参数不匹配',400);};
  await assert.rejects(f.service.recover(card.code,device),{code:'INVALID_REQUEST'});
  assert.equal(f.service.results([card.code],device)[0].state,'unverified');
  assert.equal(f.store.get('SELECT count(*) n FROM partner_redemptions').n,0);
  assert.equal(count(f,'wudi','redeem'),0);
});

test('a batch use report locks only an exactly matched card and never turns another order into success',async t=>{
  const f=fixture(t),[a,b]=issued(f),s=f.service;
  let correct=false;
  const base=f.legacy.call.bind(f.legacy);
  f.legacy.call=async(op,...args)=>op==='lookup-batch'?{results:[{cdk_code:correct?old:newer,status:'used',used:true,can_resubmit:true}]}:base(op,...args);
  assert.equal((await s.lookup([a.code],device))[0].status,'unavailable');
  assert.equal(s.card(a.code).credit_status,'');
  correct=true;
  const used=(await s.lookup([a.code],device))[0];
  assert.equal(used.credit_pending,true);assert.equal(used.can_resubmit,false);
  await assert.rejects(s.preview(a.code,device),{code:'CARD_IN_USE'});
  f.wudi.orders=async()=>({orders:[{id:'new-unknown',status:'uncertain'},{id:'old-success',status:'succeeded'}],next_before_id:null});
  const page=await s.orders({code:b.code},device);
  assert.deepEqual(page.orders.map(row=>[row.state,Boolean(row.credit_pending)]),[['used',true],['succeeded',false]]);
  assert.equal(f.service.card(b.code).credit_status,'pending');
  assert.equal(count(f,'wudi','redeem')+count(f,'legacy','redeem'),0);
});
test('an existing Wudi preview cannot conceal newly consumed card status or expose its confirmation after lookup',async t=>{
  const f=fixture(t),[,card]=issued(f),s=f.service,order=await s.preview(card.code,device);
  const input={code:card.code,attempt_id:order.attempt_id,session:proof,acknowledged:true};
  const check=await s.links.check(input,device);
  f.charged.add(newer);
  const result=await s.recover(card.code,device);
  assert.equal(result.credit_pending,true);assert.equal(result.can_check,false);
  assert.equal((await s.links.checkStatus(input,device)).confirmation,null);
  await assert.rejects(s.links.confirm({...input,confirmation:check.confirmation,confirmed:true},device),{code:'CARD_IN_USE'});
  assert.equal(count(f,'wudi','redeem'),0);
});

test('a missing site credential holds its card without calling the other adapter',async t=>{
  const f=fixture(t),[a,b]=issued(f);
  const create=(partner,linkPartner)=>new RedemptionService({store:f.store,vault:f.crypt,partner,linkPartner,mixed:true,mock:true,publicOrigin:origin});
  await assert.rejects(create(null,f.wudi).preview(a.code,device),{code:'PROVIDER_UNAVAILABLE'});
  await assert.rejects(create(f.legacy,null).preview(b.code,device),{code:'PROVIDER_UNAVAILABLE'});
  assert.equal(f.log.length,0);
});

test('an old no-task status cannot release a retry in flight, even on a second instance or restart',async t=>{
  const f=fixture(t),[,card]=issued(f),first=f.service,other=f.restart();
  const order=await first.preview(card.code,device);
  const input={code:card.code,attempt_id:order.attempt_id,session:proof,acknowledged:true};
  const status=f.wudi.status.bind(f.wudi);
  f.wudi.status=async id=>({...await status(id),status:'retryable_no_task'});
  const a=await first.links.check(input,device);
  const b=await other.links.check(input,'another-device');
  let release,received;
  const entered=new Promise(resolve=>{received=resolve;});
  const blocked=new Promise(resolve=>{release=resolve;});
  let submitted=0;
  f.wudi.redeem=async()=>{
    submitted++;received();
    if(submitted===1)await blocked;
    throw new Error('fake response lost');
  };
  const initial=first.links.confirm({...input,confirmation:a.confirmation,confirmed:true},device);
  await entered;
  try {
    const stale=await other.links.sync(other.links.latest(card.id),true);
    assert.equal(other.links.view(stale).can_check,false);
    await other.links.confirm({...input,confirmation:b.confirmation,confirmed:true},'another-device');
    assert.equal(submitted,1);
  } finally {release();await initial;}
  const restarted=f.restart(),row=await restarted.links.sync(restarted.links.latest(card.id),true);
  assert.equal(restarted.links.view(row).can_check,false);
  await assert.rejects(restarted.links.check(input,device),{code:'PREFLIGHT_UNAVAILABLE'});
  assert.equal(submitted,1);
});

test('historical records bind only from verified receipts; unknown cards and speculative Wudi rows do not charge',async t=>{
  const f=fixture(t),[a,b]=issued(f);
  await f.service.preview(a.code,device);await f.service.preview(b.code,device);
  const pending=f.service.issue([{reference:'old-pending',source_code:'SHARED-TEST-THREE',provider:'wudi'}])[0];
  f.down.add('wudi');await f.service.preview(pending.code,device);
  const noProof=f.service.issue([{reference:'old-no-data',source_code:'SHARED-TEST-FOUR',provider:'legacy'}])[0];
  f.store.run("UPDATE cards SET source_provider='',provider_basis=''");
  const before=f.log.length, restarted=f.restart();
  assert.deepEqual([a,b,pending,noProof].map(x=>restarted.card(x.code).source_provider),['legacy','wudi','','']);
  await assert.rejects(restarted.preview(noProof.code,device),{code:'CARD_ROUTE_REVIEW'});
  await assert.rejects(restarted.preview(pending.code,device),{code:'CARD_ROUTE_REVIEW'});
  f.store.run('UPDATE partner_redemptions SET next_poll=0 WHERE card_id=?',pending.id);
  await restarted.links.reconcile();
  assert.equal(f.log.length,before);assert.equal(count(f,'legacy','redeem')+count(f,'wudi','redeem'),0);
});

test('card use, pre-charge failure and a verified order have distinct customer feedback',()=>{
  for(const [state,id] of [['used','cardUsedOnly'],['unused','cardUnused'],['declined','orderFailed'],['failed_precharge','orderFailed'],['completed','orderDone']]) {
    assert.equal(responseFeedback('order',{state}).id,id);
  }
});

test('a mixed delivery with standalone and attached site labels cannot assign an adjacent unlabelled card',t=>{
  const f=fixture(t),a='兑换站：cdk.bar',b='兑换站：wudi.cdk.bar';
  for(const lines of [[a,'',old,b,'',newer],[old,'',a,newer,'',b],[a,old,'','SHARED-MIDDLE','','',b,'',newer]]) {
    const quantity=lines.includes('SHARED-MIDDLE')?3:2;
    assert.throws(()=>f.service.deliver({reference:'ambiguous-blocks',quantity,payload:lines.join('\n')}),{code:'CARD_ROUTE_REVIEW'});
  }
  assert.equal(f.store.get('SELECT count(*) n FROM cards').n,0);
  assert.equal(f.log.length,0);
});

test('a verified historical provider and a contradictory exclusive format leave no active route',async t=>{
  const f=fixture(t),[,card]=issued(f);
  await f.service.preview(card.code,device);
  const before=f.log.length;
  f.store.run("UPDATE cards SET source_provider='',provider_basis='' WHERE id=?",card.id);
  const next=new RedemptionService({store:f.store,vault:f.crypt,partner:f.legacy,linkPartner:f.wudi,
    publicOrigin:origin,mock:true,mixed:true,prefixes:{legacy:['SHARED-TEST-']}});
  assert.equal(next.card(card.code).provider_basis,'conflict');
  await assert.rejects(next.preview(card.code,device),{code:'CARD_ROUTE_REVIEW'});
  await next.reconcile();assert.equal(f.log.length,before);
});

test('persisted Wudi work still blocks manual status edits when its adapter is unavailable',async t=>{
  const f=fixture(t),[,card]=issued(f);
  await f.service.preview(card.code,device);
  const service=new RedemptionService({store:f.store,vault:f.crypt,partner:f.legacy,linkPartner:null,
    publicOrigin:origin,mock:true,mixed:true});
  const manager=service.management,detail=manager.detail(card.id,actor);
  assert.equal(detail.external_link_created,true);
  assert.equal(detail.attempt_state,'awaiting_customer');
  assert.ok(detail.manual_controls.options.every(option=>!option.allowed));
  assert.throws(()=>manager.manual.apply({card_id:card.id,status:'invalid',confirmed:true,reason:'测试',
    request_id:'fixture-manual-edit',expected_state:detail.manual_controls.expected_state},actor),{code:'MANUAL_STATUS_BLOCKED'});
});

test('order queries use original station evidence after a local preview or an external use',async t=>{
  const f=fixture(t),[a,b]=issued(f);
  const preview=await f.service.preview(a.code,device);
  const legacyCall=f.legacy.call.bind(f.legacy);
  const remoteReads=[];
  f.legacy.call=async(op,body,identity)=>{
    if(op==='lookup'){remoteReads.push(identity);return {cdk_code:old,used:true,can_resubmit:false,status:'used'};}
    if(op==='result-by-code'){remoteReads.push(identity);return {status:'completed'};}
    return legacyCall(op,body,identity);
  };
  for(const visitor of [device,'different-browser'])assert.equal((await f.service.recover(a.code,visitor)).state,'completed');
  assert.equal((await f.service.orders({code:a.code},device)).orders[0].state,'completed');
  assert.ok(remoteReads.length===6 && remoteReads.every(who=>who===device));
  assert.equal(f.store.get('SELECT state FROM attempts WHERE id=?',preview.attempt_id).state,'preview');
  assert.equal(f.service.results([b.code],device)[0].state,'unverified');
  f.store.run("UPDATE cards SET status='completed' WHERE id=?",b.id);
  let lookupCount=0;
  f.wudi.lookup=async()=>{lookupCount++;return {order:{id:'test-external-order',status:'succeeded'}};};
  assert.equal((await f.service.recover(b.code,device)).state,'succeeded');
  assert.equal(lookupCount,1);
  assert.equal(count(f,'legacy','redeem')+count(f,'wudi','redeem'),0);
});

test('receiving history from both sites blocks polling and all further source lookups',async t=>{
  const f=fixture(t),[a,b]=issued(f);
  await f.service.preview(b.code,device);
  f.store.run('INSERT INTO attempts(id,card_id,device_hash,device_enc,request_id,state,submitted_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)',
    'legacy-old',b.id,f.crypt.hash('device',device),f.crypt.encrypt(device),'old-job-id','queued',1,1,1);
  f.store.run("UPDATE cards SET source_provider='',provider_basis='',attempt_id='legacy-old' WHERE id=?",b.id);
  const next=f.restart(),before=f.log.length,card=next.card(b.code);
  assert.equal(card.provider_basis,'conflict');
  await next.reconcile();await next.links.reconcile();
  await assert.rejects(next.management.readSource(card),{code:'CARD_ROUTE_REVIEW'});
  await assert.rejects(next.recover(b.code,device),{code:'CARD_ROUTE_REVIEW'});
  assert.equal((await next.lookup([b.code],device))[0].status,'unverified');
  assert.equal(next.card(a.code).source_provider,'legacy');
  assert.equal(f.log.length,before);
});

test('opening a pre-upgrade SQLite file retains original cards, request IDs and manual status',t=>{
  const dir=mkdtempSync(join(tmpdir(),'paiplus-card-routing-'));
  let migrated;
  t.after(()=>{migrated?.close();rmSync(dir,{force:true,recursive:true});});
  const file=join(dir,'old.db'),crypt=vault(randomBytes(32).toString('base64'));
  const original=new Store(file);
  const legacy=new MockPartner(original),svc=new RedemptionService({store:original,partner:legacy,vault:crypt,mock:true,publicOrigin:origin});
  const a=svc.issue([{reference:'historical:1',source_code:old}])[0];
  const b=svc.issue([{reference:'historical:2',source_code:newer}])[0];
  const attempt='original-attempt',request='original-request';
  original.run('INSERT INTO attempts(id,card_id,device_hash,device_enc,request_id,state,submitted_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)',attempt,a.id,crypt.hash('device',device),crypt.encrypt(device),request,'queued',1,1,1);
  original.run("UPDATE cards SET status='processing',attempt_id=? WHERE id=?",attempt,a.id);
  original.run("UPDATE cards SET status='completed' WHERE id=?",b.id);
  original.run("INSERT INTO card_manual_reviews VALUES(?,?,1,'shop-admin:21','ready','used',?,?,1)",'old-manual',b.id,crypt.encrypt('fixture'),'old-review');
  for(const column of ['source_provider','provider_basis','upstream_last_try','credit_status'])original.db.exec('ALTER TABLE cards DROP COLUMN '+column);
  original.close();
  migrated=new Store(file);
  const upgraded=new RedemptionService({store:migrated,partner:new MockPartner(migrated),linkPartner:new MockWudiV2(migrated),vault:crypt,mock:true,mixed:true,publicOrigin:origin});
  assert.equal(upgraded.card(a.code).source_provider,'legacy');assert.equal(upgraded.card(a.code).attempt_id,attempt);
  assert.equal(migrated.get('SELECT request_id FROM attempts').request_id,request);
  assert.equal(upgraded.card(b.code).source_provider,'');assert.equal(upgraded.card(b.code).status,'completed');
  assert.equal(upgraded.card(b.code).credit_status,'pending');assert.equal(upgraded.results([b.code],device)[0].credit_pending,true);
  assert.equal(upgraded.management.manual.latest(b.id).id,'old-manual');
  assert.equal(upgraded.partner.calls.length,0);
});

test('spent legacy card without a verified recharge result is never labelled successful',async t=>{
  const f=fixture(t),[a]=issued(f);
  const call=f.legacy.call.bind(f.legacy);
  f.legacy.call=async(op,body,id)=>{
    if(op==='lookup')return {cdk_code:old,used:true,status:'used',can_resubmit:false};
    if(op==='result-by-code')throw new Problem('UPSTREAM_NETWORK','模拟源站维护',503);
    return call(op,body,id);
  };
  const row=await f.service.recover(a.code,device);
  assert.equal(row.state,'used');assert.equal(row.submitted,false);assert.match(row.message,/卡密已使用，到账待确认/);
  assert.equal(f.store.get('SELECT count(*) n FROM attempts').n,0);
});

test('a verified receipt conflicting with an old preview holds that card across restarts and delivery retries',async t=>{
  const f=fixture(t),[healthy,disputed]=issued(f),shop=new DatabaseSync(':memory:');
  t.after(()=>shop.close());
  shop.exec('CREATE TABLE procurement_orders(connection_id INTEGER,local_order_id INTEGER,upstream_payload TEXT)');
  shop.prepare('INSERT INTO procurement_orders VALUES(2,41,?)').run(mixedDelivery.payload);
  const attempt='disputed-old-preview';
  f.store.run('INSERT INTO attempts(id,card_id,device_hash,device_enc,request_id,state,token_enc,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)',
    attempt,disputed.id,f.crypt.hash('device',device),f.crypt.encrypt(device),'old-unsubmitted-request','preview',f.crypt.encrypt('test-preview'),1,1);
  f.store.run("UPDATE cards SET source_provider='',provider_basis='',attempt_id=? WHERE id=?",attempt,disputed.id);
  let service=f.restart();
  assert.equal(service.card(disputed.code).source_provider,'legacy');
  assert.equal(backfillCardRoutes(f.store,shop,f.crypt).reviewDeliveries,1);
  assert.equal(service.card(disputed.code).source_provider,'legacy','dry run must not alter the card');
  assert.equal(backfillCardRoutes(f.store,shop,f.crypt,{apply:true}).reviewDeliveries,1);
  for(let i=0;i<2;i++){
    const row=service.card(disputed.code);
    assert.equal(row.source_provider,'');
    assert.equal(row.provider_basis,'conflict');
    await assert.rejects(service.preview(disputed.code,device),{code:'CARD_ROUTE_REVIEW'});
    await assert.rejects(service.orders({code:disputed.code},device),{code:'CARD_ROUTE_REVIEW'});
    await assert.rejects(service.preflight(attempt,proof,device),{code:'CARD_ROUTE_REVIEW'});
    await assert.rejects(service.management.readSource(row),{code:'CARD_ROUTE_REVIEW'});
    assert.equal((await service.lookup([disputed.code],device))[0].status,'unverified');
    assert.throws(()=>service.deliver(mixedDelivery),{code:'CARD_ROUTE_REVIEW'});
    assert.equal(service.card(healthy.code).source_provider,'legacy');
    service=f.restart();
  }
  assert.equal(f.log.length,0);
});

test('archived procurement delivery backfill is dry-runnable, atomic, idempotent and leaves card status unchanged',t=>{
  const f=fixture(t),[a,b]=issued(f),shop=new DatabaseSync(':memory:');t.after(()=>shop.close());
  shop.exec('CREATE TABLE procurement_orders(connection_id INTEGER,local_order_id INTEGER,upstream_payload TEXT)');
  const insert=shop.prepare('INSERT INTO procurement_orders VALUES(2,41,?)');insert.run(mixedDelivery.payload);
  f.store.run("UPDATE cards SET source_provider='',provider_basis=''");
  f.store.run("UPDATE cards SET status='completed' WHERE id=?",a.id);
  const check=apply=>backfillCardRoutes(f.store,shop,f.crypt,{apply});
  assert.equal(check(false).matchedCards,2);assert.equal(f.service.card(a.code).source_provider,'');
  f.store.run("UPDATE cards SET source_provider='legacy' WHERE id=?",b.id);
  assert.equal(check(true).reviewDeliveries,1);assert.equal(f.service.card(a.code).source_provider,'');
  assert.equal(f.service.card(b.code).provider_basis,'conflict');
  // A separate clean historical row exercises the exact fingerprint and success cases below.
  f.store.run("UPDATE cards SET source_provider='',provider_basis='' WHERE id=?",b.id);
  shop.prepare('UPDATE procurement_orders SET upstream_payload=?').run(mixedDelivery.payload+'\n');
  assert.equal(check(true).reviewDeliveries,1);
  shop.prepare('UPDATE procurement_orders SET upstream_payload=?').run(mixedDelivery.payload);
  assert.equal(check(true).matchedCards,2);assert.equal(check(true).alreadyBound,2);
  assert.equal(f.service.card(a.code).status,'completed');assert.equal(f.service.card(b.code).source_provider,'wudi');
  assert.equal(f.log.length,0);
});

test('automatic purchase tags every card in the management API and survives duplicate webhooks and restart', async t=>{
  const f=fixture(t), post=await httpFixture(t,f);
  const payload='卡密（CDK） ： '+old+' ｜ 兑换站点地址 ： HTTPS://CDK.BAR/r\r\n兑换网站：wudi.cdk.bar；卡密CDK：'+newer;
  const request={...mixedDelivery,payload};
  const delivered=await post('integration/deliver',request);
  assert.deepEqual(await post('integration/deliver',request),delivered);
  assert.equal(f.log.length,0);
  const restarted=f.restart();
  for(const [i,site] of ['cdk.bar','wudi.cdk.bar'].entries()){
    const card=restarted.card(delivered.cards[i].code);
    const detail=await post('management/detail',{actor,card_id:card.id});
    assert.equal(detail.source_site,site);
    assert.equal(card.provider_basis,'delivery');
    assert.ok(!delivered.payload.includes(site));
  }
  assert.equal(f.store.get('SELECT count(*) n FROM cards').n,2);
  assert.throws(()=>restarted.deliver({...request,payload:payload.replace('CDK.BAR','wudi.cdk.bar')}),{code:'DELIVERY_CONFLICT'});
  assert.throws(()=>restarted.deliver({...request,reference:'other',payload:payload.replace('CDK.BAR','cdk.bar.example.invalid')}),{code:'CARD_ROUTE_REVIEW'});
  assert.equal(f.log.length,0);
});

test('one customer form handles CDK preflight, refresh, device ownership, confirmation and lookup',async t=>{
  const f=fixture(t),post=await httpFixture(t,f),stranger=await httpFixture(t,f);
  const [card,wudi]=issued(f);
  const start=await post('partner-link',{code:card.code,provider:'wudi'});
  assert.equal(start.state,'awaiting_customer');
  assert.equal(start.protocol,2);
  assert.equal(start.can_check,true);
  assert.equal(start.card.plan_name,'plus');
  const request={attempt_id:start.attempt_id,code:card.code,session:proof,acknowledged:true,provider:'wudi'};
  await post('partner-check',{...request,acknowledged:false},409);
  await post('partner-check',{...request,code:wudi.code},404);
  await stranger('partner-check',request,404);
  assert.equal(f.log.length,1);
  const check=await post('partner-check',request);
  assert.equal(check.preflight.status,'ready');
  assert.equal(check.preflight.subscription.email,JSON.parse(proof).email);
  assert.ok(Date.parse(check.preflight.expiresAt)>Date.now() && check.confirmation);
  assert.ok(!JSON.stringify(check).includes('synthetic-fixture-only'));
  const refresh=await post('result-by-code',{code:card.code});
  assert.equal(refresh.can_check,true);
  assert.equal(refresh.confirmation,null);
  const confirm={attempt_id:start.attempt_id,code:card.code,confirmation:check.confirmation,confirmed:true};
  await stranger('partner-confirm',confirm,404);
  await post('partner-confirm',{...confirm,confirmed:false},409);
  await post('partner-confirm',{...confirm,confirmation:'wrong'},409);
  assert.equal(count(f,'legacy','redeem'),0);
  const results=await Promise.all([post('partner-confirm',confirm),post('partner-confirm',confirm)]);
  assert.ok(results.every(x=>!x.can_check && !x.confirmation));
  assert.equal(count(f,'legacy','redeem'),1);
  assert.equal((await post('partner-orders',{code:card.code})).orders[0].provider,'legacy');
  assert.ok(f.log.every(x=>x.site==='legacy'));
});

test('CDK mismatched receipts, malformed replies and rejected subscriptions cannot authorize a charge',async t=>{
  const f=fixture(t),post=await httpFixture(t,f);
  const [{code}]=issued(f);
  const original=f.legacy.call;
  f.legacy.call=async()=>({redemption_token:'fixture-only',product:'gpt',cdk_code:newer});
  await post('partner-link',{code},502);
  f.legacy.call=original;
  const {attempt_id}=await post('partner-link',{code});
  const req={code,attempt_id,session:proof,acknowledged:true};
  const sample={email:'fixture@example.invalid',currentPlan:'free',preflight_token:'private-fixture'};
  for (const mismatch of [{cdk_code:newer},{can_redeem:'false'},{uncertain:true}]) {
    f.legacy.call=async()=>({...sample,...mismatch});
    await post('partner-check',req,502);
    assert.equal(f.store.get('SELECT confirmation_hash FROM attempts').confirmation_hash,'');
  }
  f.legacy.call=async()=>({...sample,currentPlan:'plus',has_active_subscription:true});
  const result=await post('partner-check',req);
  assert.equal(result.preflight.code,'ACCOUNT_PLAN_INCOMPATIBLE');
  assert.equal(result.confirmation,null);
  assert.ok(!JSON.stringify(result).includes('private-fixture'));
});

test('CDK expiration and a lost confirmation response never cause a second charge',async t=>{
  const f=fixture(t),post=await httpFixture(t,f);
  const [{code}]=issued(f);
  const {attempt_id}=await post('partner-link',{code});
  const check=()=>post('partner-check',{code,attempt_id,session:proof,acknowledged:true});
  const confirm={code,attempt_id,confirmation:(await check()).confirmation,confirmed:true};
  f.store.run('UPDATE attempts SET checked_at=? WHERE id=?',Date.now()-901000,attempt_id);
  assert.equal((await post('partner-confirm',confirm,409)).code,'PREFLIGHT_EXPIRED');
  assert.equal(count(f,'legacy','redeem'),0);
  confirm.confirmation=(await check()).confirmation;
  f.lose.add('legacy');
  assert.equal((await post('partner-confirm',confirm)).state,'uncertain');
  f.store.run('UPDATE mock_tasks SET submitted_at=? WHERE code=?',Date.now()-5000,old);
  await post('partner-confirm',confirm);
  assert.equal((await post('result-by-code',{code})).state,'completed');
  assert.equal(count(f,'legacy','redeem'),1);
  assert.equal(count(f,'legacy','result'),1);
});
