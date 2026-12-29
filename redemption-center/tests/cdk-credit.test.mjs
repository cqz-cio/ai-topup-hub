import assert from 'node:assert/strict'
import test from 'node:test'
import { randomBytes } from 'node:crypto'
import { Store } from '../server/store.mjs'
import { vault } from '../server/security.mjs'
import { RedemptionService } from '../server/service.mjs'
import { Partner } from '../server/partner.mjs'
import { cdkCheckout, checkoutView } from '../server/cdk-checkout.mjs'

const source = 'FIXTURE-ONLY-CDK-100'
const customer = 'customer@example.invalid'
const device = 'browser-fixture-not-a-real-device'
const receipt = { status:'completed', account_email:customer, cdk_code:source }
async function fixture(t, scenario={}) {
  const store = new Store(':memory:')
  t.after(()=>store.close())
  const calls = [], devices = new Set(), unexpected = []
  let submission
  const partner = new Partner({password:'test-only',fetchImpl:async (url,options)=>{
    const body = JSON.parse(options.body), name = new URL(url).pathname.split('/').at(-1)
    calls.push(name)
    devices.add(options.headers['X-Redemption-Device'])
    const ok=data=>Response.json({ok:true,data})
    if(url!=='https://cdk.bar/api/partner/v1/'+name || (body.code && body.code!==source)) unexpected.push('station')
    if(name==='preview')return ok({redemption_token:'fixture-preview',product:'gpt',plan:'plus',payment_country:'PH'})
    if(name==='preflight'){
      if(body.redemption_token!=='fixture-preview'||JSON.parse(body.credential.session).user.email!==customer) unexpected.push('check')
      return ok({email:customer,currentPlan:'free',preflight_token:'fixture-authorization',...scenario.preflight})
    }
    if(name==='redeem'){
      submission=body.client_request_id
      if(!submission || body.preflight_token!=='fixture-authorization'||body.redemption_token!=='fixture-preview'||body.credential) unexpected.push('confirm')
      if(scenario.lost)throw new Error('lost reply after acceptance')
      return ok(scenario.submit || {status:'queued'})
    }
    if(name==='lookup')return ok({cdk_code:source,status:'used',used:true,can_resubmit:false})
    if(name==='result'){
      if(body.token!=='fixture-preview')unexpected.push('wrong token')
      if(scenario.fallback)return new Response('{}',{status:404})
    }
    if(['result','result-by-code'].includes(name))return ok({client_request_id:submission,...receipt,...scenario.result})
    unexpected.push('unknown operation')
    throw Error('unexpected request')
  }})
  const key = vault(randomBytes(32).toString('base64'))
  const restart=()=>new RedemptionService({store,vault:key,partner,mixed:true,mock:true,publicOrigin:'https://fixture.invalid'})
  const service=restart()
  const delivery=service.deliver({reference:'shop:2:order:299',quantity:1,payload:'卡密：'+source+' | 兑换站：https://cdk.bar/'})
  const {code}=delivery.cards[0]
  assert.equal(service.management.row(service.card(code)).source_site,'cdk.bar')
  const {attempt_id}=checkoutView(await service.preview(code,device))
  const check=()=>cdkCheckout(service,'partner-check',{code,attempt_id,session:JSON.stringify({user:{email:customer},demo:true}),acknowledged:true},device)
  const confirm=confirmation=>cdkCheckout(service,'partner-confirm',{code,attempt_id,confirmation,confirmed:true},device)
  const poll=async (s=service)=>{
    store.run('UPDATE attempts SET last_poll=0 WHERE id=?',attempt_id)
    return checkoutView(await s.recover(code,device))
  }
  t.after(()=>{
    assert.deepEqual(unexpected,[])
    assert.equal(devices.size,1)
    assert.ok(calls.filter(x=>x==='redeem').length<=1)
  })
  return {service,code,store,check,confirm,poll,restart,calls}
}

test('CDK: a mismatched preflight cannot authorize a debit',async t=>{
  const f=await fixture(t,{preflight:{email:'different@example.invalid'}})
  await assert.rejects(f.check(),{code:'ACCOUNT_CHECK_MISMATCH'})
  assert.deepEqual(f.calls,['preview','preflight'])
  assert.equal(f.store.get('SELECT confirmation_hash FROM attempts').confirmation_hash,'')
})

for(const [name,scenario] of Object.entries({
  queued:{}, immediate:{submit:receipt}, lost:{lost:true}, byCode:{lost:true,fallback:true}
}))test('CDK: exactly one debit, confirmed credit and durable history / '+name,async t=>{
  const f=await fixture(t,scenario)
  const checked=await f.check()
  assert.equal(checked.preflight.status,'ready')
  assert.equal(checked.preflight.subscription.email,customer)
  assert.deepEqual(f.calls,['preview','preflight'])
  const [reply]=await Promise.all([f.confirm(checked.confirmation),f.confirm(checked.confirmation)])
  assert.equal(reply.state,scenario.lost?'uncertain':scenario.submit?'completed':'queued')
  assert.equal(f.store.get('SELECT preflight_enc FROM attempts').preflight_enc,'')
  const restarted=f.restart()
  const result=await f.poll(restarted)
  assert.equal(result.state,'completed')
  assert.equal(restarted.card(f.code).credit_status,'confirmed')
  assert.equal((await restarted.orders({code:f.code},device)).orders[0].state,'completed')
  assert.equal((await restarted.lookup([f.code],device))[0].status,'completed')
  assert.equal((await restarted.preview(f.code,device)).state,'completed')
  assert.equal(f.calls.filter(x=>x==='redeem').length,1)
  if(scenario.fallback)assert.deepEqual(f.calls.slice(-2),['result','result-by-code'])
  assert.doesNotMatch(JSON.stringify(result),/fixture-preview|fixture-authorization|FIXTURE-ONLY|customer@example/)
})

for(const [name,conflict] of Object.entries({
  code:{cdk_code:'FIXTURE-WRONG'},account:{account_email:'different@example.invalid'},
  request:{client_request_id:'unrelated-order'},ticket:{redemption_token:'other-intent'},
  uncertain:{uncertain:true},malformed:{uncertain:'false'}
}))test('CDK: inconsistent completion stays unconfirmed / '+name,async t=>{
  const scenario={submit:{...receipt,...conflict},result:conflict}
  const f=await fixture(t,scenario)
  const checked=await f.check()
  assert.equal((await f.confirm(checked.confirmation)).state,'uncertain')
  const pending=await f.poll()
  assert.equal(pending.credit_pending,true)
  assert.equal(pending.can_check,false)
  assert.equal(f.service.card(f.code).credit_status,'pending')
  assert.equal(f.service.data(f.store.get('SELECT * FROM attempts')).email,customer)
  scenario.result={}
  assert.equal((await f.poll(f.restart())).state,'completed')
  assert.equal(f.service.card(f.code).credit_status,'confirmed')
})

for(const status of ['declined','failed_precharge','cancelled','failed'])test('CDK: no success on '+status,async t=>{
  const f=await fixture(t,{result:{status}})
  const checked=await f.check()
  await f.confirm(checked.confirmation)
  assert.equal((await f.poll()).state,status==='cancelled'?'cancelled':'failed')
  assert.notEqual(f.service.card(f.code).credit_status,'confirmed')
  assert.equal((await f.confirm(checked.confirmation)).can_check,false)
})
