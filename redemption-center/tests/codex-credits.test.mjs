import test from 'node:test'
import assert from 'node:assert/strict'
import { creditPoints, phOffer, checkCdkAccount, checkWudiAccount, checkWudiReceipt,
  requireCreditAuthorization, consistentReceipt, checkCreditDelivery } from '../server/codex-credits.mjs'

test('ordinary subscriptions and unrelated stock stay outside the credit scope',()=>{
  for(const id of [29,30,31,32,33,35,37,45,65,127,50,51]){
    assert.equal(creditPoints({product_id:id,sku_id:id}),null)
  }
  assert.equal(creditPoints({product_id:49,sku_id:49}),2500)
  assert.throws(()=>creditPoints({product_id:49,sku_id:46}))
  assert.throws(()=>creditPoints({product_id:30,sku_id:139}))
})
test('require shop 1 and explicit sites, never use a subscription or account package',()=>{
  const meta={order_id:77,product_id:130,sku_id:139}
  assert.throws(()=>checkCreditDelivery(meta,'shop:2:order:77',[{provider:'wudi'}]))
  assert.throws(()=>checkCreditDelivery(meta,'shop:1:order:77',[{provider:'legacy',account:{}}]))
  assert.throws(()=>checkCreditDelivery(meta,'shop:1:order:77',[{provider:'wudi'},{provider:''}]))
})
test('accept only PH credit names with one unambiguous amount',()=>{
  for(const name of ['Codex 2,500 Credits','Codex 2500 点数充值｜菲律宾','Credits 2500','codex_credit2500_ph']){
    assert.equal(phOffer({plan_name:name,region:'PH'}),2500,name)
  }
  assert.equal(phOffer({plan_name:'Credits',payment_country:'PH',credit_amount:500}),500)
  for(const extra of [{points:250},{billing_currency:'CLP'},{region_name:'Chile'},{region:''},
      {duration_months:1},{require_plus_promo:true},{plan_flow:'card_attach'},{product:'gemini'},
      {plan_name:'ChatGPT Plus 150'},{plan_name:'150'},{plan_name:'Credits'},{plan_name:'Codex 150 Credits 250'},
      {plan_name:'Codex 150 Credits (CL)'},{plan_name:'Codex 150 Credits + Plus'}]){
    assert.equal(phOffer({plan_name:'Codex 150 Credits',region:'PH',...extra}),null)
  }
})
test('Wudi requires a uniquely selected paid PHP account',()=>{
  const a={active:true,plan:'plus',currency:'PHP',selected:true}
  const run=accounts=>checkWudiAccount(150,{status:'ready',subscription:{email:'test@example.invalid',accounts}})
  run([a])
  for(const rows of [[a,a],[],[{...a,selected:false}],[{...a,active:null}],[{...a,currency:'USD'}],
    [{...a,plan:'free'}],[{...a,subscriptionStatus:'expired'}],[{...a,expiresAt:'2021-01-01'}]]){
    assert.throws(()=>run(rows))
  }
})
test('CDK requires actual subscription currency and nonexpired paid plan',()=>{
  const d={current_plan:'ChatGPT Pro',active:true,settlement_currency:'PHP'}
  const run=(fields,overrides)=>checkCdkAccount(500,{...d,...overrides},fields)
  run({settlement_currency:'PHP'})
  assert.throws(()=>run({last_payment:{currency:'PHP'}}))
  assert.throws(()=>run({settlement_currency:'PHP',billing_currency:'USD'}))
  assert.throws(()=>run({settlement_currency:'PHP'},{active_until:1}))
  assert.throws(()=>run({settlement_currency:'PHP'},{current_plan:'free'}))
})
test('stale approval or receipt conflicts cannot be used to authorize or claim success',()=>{
  const old={id:'one',phCreditPoints:250}
  checkWudiReceipt(250,{id:'one'},old,'request')
  assert.throws(()=>checkWudiReceipt(250,{id:'two'},old,'request'))
  assert.throws(()=>checkWudiReceipt(250,{id:'one',client_request_id:'other'},old,'request'))
  assert.throws(()=>requireCreditAuthorization(250,{points:250,until:1},Date.now()))
  assert.throws(()=>requireCreditAuthorization(250,{points:500},Date.now()))
  assert.equal(consistentReceipt(250,{credits:500}),false)
  assert.equal(consistentReceipt(250,{plan:'plus'}),false)
  assert.equal(consistentReceipt(250,{product:'grok'}),false)
  assert.equal(consistentReceipt(250,{duration_months:1}),false)
})
