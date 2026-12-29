import {strict as assert} from 'node:assert'
import test from 'node:test'
import {scenario,plans} from './codex-fixture.mjs'

for(const site of ['wudi','legacy']){
 for(const plan of plans) test(site+' PH '+plan.points,async t=>{
   const f=scenario(t,plan,site)
   const p=await f.preview()
   assert.equal(p.card.region,'PH')
   assert.equal(p.card.plan_name,'Codex '+plan.points+' 点数充值')
   const a=await f.check(p)
   assert.equal(a.preflight.status,'ready')
   assert.ok(a.confirmation)
   assert.ok(!f.calls.includes('redeem'))
   const order=await f.confirm({...a,attempt_id:p.attempt_id})
   assert.equal(order.state,'queued')
   const done=await f.poll()
   assert.ok(['succeeded','completed'].includes(done.state),done.state)
   await f.confirm({...a,attempt_id:p.attempt_id})
   assert.equal(f.calls.filter(n=>n==='redeem').length,1)
 })
 for(const [kind,data] of Object.entries({wrongPoints:{points:2500},otherRegion:{region:'CL'},subscription:{name:'ChatGPT Plus'},wrongLabel:{name:'Codex 500 Credits'}})){
   test(site+' reject '+kind,async t=>{
     const f=scenario(t,plans[0],site,data)
     if(site==='legacy') await assert.rejects(f.preview(), e=>e.code==='CREDIT_OFFER_MISMATCH')
     else {
       const p=await f.preview()
       assert.notEqual(p.can_check,true)
       assert.ok(p.query_error)
       await assert.rejects(f.check(p))
     }
     assert.equal(f.calls.includes('redeem'),false)
     assert.equal(f.calls.includes('account-check'),false)
     assert.equal(f.calls.includes('preflight'),false)
   })
 }
 for(const [kind,data] of Object.entries({free:{paid:false},otherCurrency:{currency:'USD'},noCurrency:{currency:''},decline:{decline:true}})){
   test(site+' reject '+kind,async t=>{
     const f=scenario(t,plans[0],site,data)
     const p=await f.preview()
     if(site==='legacy'&&!data.decline)await assert.rejects(f.check(p),e=>e.code==='CREDIT_PHP_REQUIRED'||e.code==='CREDIT_SUBSCRIPTION_REQUIRED')
     else {
       const a=await f.check(p)
       assert.equal(a.preflight.status,'failed')
       assert.ok(!a.confirmation)
     }
     await assert.rejects(f.confirm({...p,confirmation:'not-authorized'}))
     assert.ok(!f.calls.includes('redeem'))
   })
 }
 test(site+' conflicting receipt cannot mark paid',async t=>{
   const f=scenario(t,plans[0],site,{badReceipt:true})
   const a=await f.check(await f.preview())
   await f.confirm(a)
   const done=await f.poll()
   assert.ok(!['succeeded','completed'].includes(done.state))
   assert.notEqual(f.service.card(f.code).status,'completed')
   assert.equal(f.calls.filter(c=>c==='redeem').length,1)
 })
 test(site+' bound order metadata cannot be swapped on retry',t=>{
   const f=scenario(t,plans[0],site)
   assert.throws(()=>f.service.deliver({...f.order,metadata:{...f.order.metadata,product_id:46,sku_id:46}}),e=>e.code==='CARD_ROUTE_REVIEW')
   assert.throws(()=>f.service.deliver({...f.order,metadata:undefined}),e=>e.code==='CARD_ROUTE_REVIEW')
   assert.equal(f.service.card(f.code).product_id,130)
 })
}
test('delayed Wudi check rejects non-PHP account',async t=>{
 const f=scenario(t,plans[0],'wudi',{async:true,currency:'USD'})
 const p=await f.preview()
 const a=await f.check(p)
 assert.ok(!a.confirmation)
 const result=await f.pollCheck(p)
 assert.equal(result.preflight.status,'failed')
 assert.equal(result.preflight.code,'CREDIT_PHP_REQUIRED')
 assert.ok(!result.confirmation)
})
test('cdk unknown product is held',async t=>{
 const f=scenario(t,plans[0],'legacy',{product:'credits'})
 await assert.rejects(f.preview(),e=>e.code==='PREVIEW_UNSUPPORTED')
})
for(const [kind,payload] of Object.entries({missing:'TEST-ONLY-CARD-288',unknown:'TEST-ONLY-CARD-288\n兑换网址：https://example.invalid/',conflict:'兑换站：wudi.cdk.bar\nTEST-ONLY-CARD-288\n兑换站：cdk.bar'})){
 test('reject '+kind+' route',t=>assert.throws(()=>scenario(t,plans[0],'wudi',{payload}),e=>e.code==='CARD_ROUTE_REVIEW'||e.code==='DELIVERY_FORMAT'))
}
test('preserve explicit 兑换码 + 兑换链接 route',t=>{
 const f=scenario(t,plans[0],'wudi',{payload:'兑换码：TEST-ONLY-CARD-288\n兑换链接：https://wudi.cdk.bar/'})
 assert.equal(f.delivery.count,1)
})
test('wrong SKU cannot issue',t=>assert.throws(()=>scenario(t,plans[0],'wudi',{meta:{sku_id:140}}),e=>e.code==='CREDIT_OFFER_MISMATCH'))
import {makeServer} from '../server/http.mjs'

for(const site of ['wudi','legacy'])for(const plan of plans)
 test('local HTTP checkout '+site+' '+plan.points,async t=>{
   const f=scenario(t,plan,site)
   const integration='local-only-integration-test-header-placeholder'
   const origin='https://our-shop.example.invalid'
   const server=makeServer({service:f.service,config:{publicOrigin:origin,integrationToken:integration,mode:'mock',examples:[]},staticDir:'.'})
   await new Promise((resolve,reject)=>server.listen(0,'127.0.0.1',resolve).once('error',reject))
   t.after(()=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections()}))
   const base='http://127.0.0.1:'+server.address().port+'/api/'
   let cookie=''
   async function call(path,body){
    const headers=path==='integration/deliver'?{authorization:'Bearer '+integration}:{Origin:origin,'X-Pai-Request':'1',Cookie:cookie}
    const r=await fetch(base+path,{method:body?'POST':'GET',redirect:'error',signal:AbortSignal.timeout(2500),headers:{'Content-Type':'application/json',...headers},body:body?JSON.stringify(body):undefined})
    if(r.headers.has('set-cookie'))cookie=r.headers.get('set-cookie').split(';')[0]
    assert.match(r.headers.get('cache-control'),/no-store/)
    const payload=await r.json()
    assert.equal(r.status,200,path+' '+String(payload.error?.code||''))
    assert.ok(!JSON.stringify(payload).includes('TEST-ONLY-'))
    return payload.data
   }
   assert.equal((await call('session')).partner_protocol,2)
   const issued=await call('integration/deliver',f.order)
   const code=issued.cards[0].code
   assert.equal(f.code,code)
   assert.ok(!issued.payload.includes('cdk.bar'))
   const preview=await call('partner-link',{code})
   assert.equal(preview.protocol,2)
   assert.equal(preview.card.plan_name,'Codex '+plan.points+' 点数充值')
   assert.ok(!preview.redeem_url&&!preview.redemption_code)
   const req={code,attempt_id:preview.attempt_id}
   const ready=await call('partner-check',{...req,session:JSON.stringify({user:{email:'test-only@example.invalid'},demo:true}),acknowledged:true})
   assert.equal(ready.preflight.status,'ready')
   assert.ok(!f.calls.includes('redeem'))
   const queued=await call('partner-confirm',{...req,confirmation:ready.confirmation,confirmed:true})
   assert.equal(queued.state,'queued')
   f.finish()
   const final=await call('result-by-code',{code})
   assert.ok(['completed','succeeded'].includes(final.state))
   assert.equal(f.calls.filter(x=>x==='redeem').length,1)
 })
test('a Wudi status without card attributes keeps the original verified offer',async t=>{
 const f=scenario(t,plans[3],'wudi',{bare:true})
 const a=await f.check(await f.preview())
 assert.ok(a.confirmation)
 await f.confirm(a)
 assert.equal((await f.poll()).state,'succeeded')
 assert.equal(f.calls.filter(n=>n==='redeem').length,1)
})
test('Wudi wrong initial preview stays in review without issuing another preview',async t=>{
 const f=scenario(t,plans[0],'wudi',{points:250})
 const p=await f.preview()
 assert.equal(p.state,'manual_review')
 assert.ok(p.query_error)
 f.finish()
 await f.service.links.reconcile()
 const again=await f.preview()
 assert.equal(again.state,'manual_review')
 await assert.rejects(f.check(again))
 assert.deepEqual(f.calls,['preview'])
})
test('Wudi conflicting history cannot mark a card credited',async t=>{
 const f=scenario(t,plans[0],'wudi',{points:250})
 await assert.rejects(f.service.links.orders({code:f.code}),e=>e.code==='CREDIT_OFFER_MISMATCH')
 assert.equal(f.service.card(f.code).credit_status,'')
})
test('multiple sources in a purchase keep per-card ownership; a conflict rolls back',t=>{
 const f=scenario(t,plans[3],'wudi')
 const order={reference:'shop:1:order:98885',metadata:{...f.order.metadata,order_id:98885},quantity:2,
  payload:'兑换码：EXAMPLE-AAAAA | 兑换链接：https://wudi.cdk.bar/\n兑换站：cdk.bar | 卡密：EXAMPLE-BBBBB'}
 const receipts=f.service.deliver(order)
 assert.deepEqual(receipts.cards.map(({code})=>f.service.card(code).source_provider),['wudi','legacy'])
 const bad={...order,reference:'shop:1:order:98886',metadata:{...order.metadata,order_id:98886},payload:order.payload.replace('EXAMPLE-AAAAA','EXAMPLE-CCCCC')}
 assert.throws(()=>f.service.deliver(bad),e=>e.code==='SOURCE_DUPLICATE')
 assert.equal(f.store.get('SELECT count(*) n FROM cards').n,3)
})
for(const provider of ['legacy','wudi']){
 test(provider+' expired approval cannot charge',async t=>{
  const f=scenario(t,plans[0],provider)
  const a=await f.check(await f.preview())
  if(provider==='legacy')f.store.run('UPDATE attempts SET checked_at=?',Date.now()-125000)
  else f.service.links.checks.get(a.attempt_id).expires=Date.now()-1
  await assert.rejects(f.confirm(a),e=>e.code==='PREFLIGHT_EXPIRED')
  assert.ok(!f.calls.includes('redeem'))
 })
 test(provider+' racing confirmations submit once',async t=>{
  const f=scenario(t,plans[1],provider)
  const a=await f.check(await f.preview())
  const results=await Promise.allSettled([f.confirm(a),f.confirm(a)])
  assert.ok(results.some(v=>v.status==='fulfilled'))
  assert.equal(f.calls.filter(n=>n==='redeem').length,1)
 })
}
