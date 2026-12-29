import {strict as assert} from 'node:assert'
import {randomBytes} from 'node:crypto'

export const plans=[{"pid": 130, "sid": 139, "points": 150, "source": 288, "public_title": "Codex 150 点数充值｜菲律宾"}, {"pid": 46, "sid": 46, "points": 250, "source": 289, "public_title": "Codex 250 点数充值｜菲律宾"}, {"pid": 47, "sid": 47, "points": 500, "source": 290, "public_title": "Codex 500 点数充值｜菲律宾"}, {"pid": 131, "sid": 140, "points": 750, "source": 291, "public_title": "Codex 750 点数充值｜菲律宾"}, {"pid": 48, "sid": 48, "points": 1000, "source": 292, "public_title": "Codex 1000 点数充值｜菲律宾"}, {"pid": 132, "sid": 141, "points": 1500, "source": 293, "public_title": "Codex 1500 点数充值｜菲律宾"}, {"pid": 49, "sid": 49, "points": 2500, "source": 294, "public_title": "Codex 2500 点数充值｜菲律宾"}]
const {Store}=await import('../server/store.mjs')
const {vault}=await import('../server/security.mjs')
const {RedemptionService}=await import('../server/service.mjs')
const {Partner}=await import('../server/partner.mjs')
const {WudiV2}=await import('../server/wudi-v2.mjs')
const {checkoutView,cdkCheckout}=await import('../server/cdk-checkout.mjs')
const email='test-only@example.invalid', device='mock-browser-test-671454'
const mockAccount=JSON.stringify({user:{email},demo:true})
export function scenario(t,plan,site,opts={}){
 const store=new Store(':memory:')
 t.after(()=>store.close())
 const key=vault(randomBytes(32).toString('base64'))
 const country=opts.region??'PH',currency=opts.currency??'PHP',paid=opts.paid??true
 const denom=opts.points??plan.points
 const sku=opts.name??('Codex '+denom+' Credits')
 const source='TEST-ONLY-'+plan.source+'-PH'
 const orderID=900000+plan.pid
 const metadata={order_id:orderID,order_no:'FIXTURE-'+orderID,product_id:plan.pid,sku_id:plan.sid,product_name:plan.public_title}
 const order={reference:'shop:1:order:'+orderID,quantity:1,metadata:{...metadata,...opts.meta},payload:opts.payload??('卡密：'+source+'\n兑换地址：https://'+(site==='legacy'?'cdk.bar':'wudi.cdk.bar')+'/')}
 const calls=[],unexpected=[]
 let state='awaiting_customer',request
 const expires=new Date(Date.now()+120000).toISOString()
 const current=paid?'plus':'free'
 let stale=false,seq=0;const view=()=>({ok:true,id:'mock-order-'+plan.source,client_request_id:request,status:state,expires_at:expires,card:{plan_name:sku,region:country,require_plus_promo:false,credit_amount:stale?333:denom}})
 function route(kind,name){
   calls.push(name)
   if(site!==kind)unexpected.push('wrong partner '+kind)
 }
 const wudi=new WudiV2({key:'wpk_simulated_fixture_only_no_value',fetchImpl:async(url,options)=>{
   const name=new URL(url).pathname.replace('/api/partner/v1/','')
   const body=JSON.parse(options.body)
   route('wudi',name)
   if(name==='preview'){request=body.client_request_id;return Response.json(view())}
   if(name==='status'){if(opts.badReceipt&&state==='succeeded')stale=true; const data=view(); if(opts.bare)delete data.card;return Response.json(data)}
   if(name==='account-check'||name==='account-check/status')return Response.json({ok:true,id:'unit-check',status:opts.async&&seq++===0?'running':opts.decline?'failed':'ready',code:opts.decline?'ACCOUNT_PLAN_INCOMPATIBLE':null,expiresAt:expires,currentPlan:current,subscription:{email,accountCount:1,accounts:[{selected:true,plan:current,active:paid,currency,...opts.account}]}})
   if(name==='redeem'){state='queued';return Response.json(view())}
   if(name==='orders')return Response.json({ok:true,orders:[view()]})
   if(name==='lookup')return Response.json({ok:true,order:view()})
   unexpected.push(name);throw Error(name)
 }})
 const legacy=new Partner({password:'mock-not-a-password',fetchImpl:async(url,options)=>{
   const name=new URL(url).pathname.split('/').pop(),body=JSON.parse(options.body)
   route('legacy',name)
   const ok=data=>Response.json({ok:true,data})
   if(name==='preview')return ok({redemption_token:'example-preview',product:opts.product??'gpt',plan:sku,plan_flow:'credits',payment_country:country,payment_currency:'PHP'})
   if(name==='preflight')return ok({email,currentPlan:current,subscription_has_active:paid,settlement_currency:currency,can_redeem:!opts.decline,preflight_token:'example-authorization'})
   if(name==='redeem'){request=body.client_request_id;return ok({status:'queued'})}
   if(name==='lookup')return ok({cdk_code:source,status:'used',used:true,can_resubmit:false})
   if(name==='result'||name==='result-by-code')return ok({client_request_id:request,status:'completed',account_email:email,cdk_code:source,...(opts.badReceipt?{points:5000}:{})})
   unexpected.push(name);throw Error(name)
 }})
 const service=new RedemptionService({store,vault:key,partner:legacy,linkPartner:wudi,mixed:true,mock:true,publicOrigin:'https://our-shop.example.invalid'})
 t.after(()=>assert.deepEqual(unexpected,[]))
 const delivery=service.deliver(order)
 const {code}=delivery.cards[0]
 assert.ok(code.startsWith('PAIPLUS-'))
 assert.ok(delivery.payload.includes('https://our-shop.example.invalid/'))
 assert.ok(!delivery.payload.includes(source)&&!delivery.payload.includes('cdk.bar'))
 assert.equal(service.deliver(order).cards[0].code,code)
 const row=service.card(code)
 assert.deepEqual([row.product_id,row.sku_id,row.source_provider],[plan.pid,plan.sid,site])
 const preview=async()=>checkoutView(await service.preview(code,device))
 const check=p=>site==='legacy'?cdkCheckout(service,'partner-check',{code,attempt_id:p.attempt_id,session:mockAccount,acknowledged:true},device):service.links.check({code,attempt_id:p.attempt_id,session:mockAccount,acknowledged:true},device)
 const pollCheck=async p=>{
   const check=service.links.checks.get(p.attempt_id)
   check.nextPoll=0
   return service.links.checkStatus({code,attempt_id:p.attempt_id},device)
 }
 const confirm=p=>{
   const body={code,attempt_id:p.attempt_id,confirmed:true,confirmation:p.confirmation}
   return site==='legacy'?cdkCheckout(service,'partner-confirm',body,device):service.links.confirm(body,device)
 }
 const finish=()=>{
   state='succeeded'
   store.run('UPDATE attempts SET last_poll=0')
   store.run('UPDATE partner_redemptions SET next_poll=0')
 }
 const poll=async()=>{
   finish()
   return checkoutView(await service.recover(code,device))
 }
 return {preview,check,confirm,poll,calls,sku,order,delivery,service,store,pollCheck,code,finish}
}
