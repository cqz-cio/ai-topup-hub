import { Problem, id } from './security.mjs'
import { RedemptionService } from './service.mjs'
import { checkoutView, cdkCheckout } from './cdk-checkout.mjs'

const conflict=()=>new Problem('STOCK_TRIAL_CONFLICT','库存或开关状态已变化，请刷新后再试。',409)
const ttl=600000
const ended=()=>new Problem('STOCK_CHECK_ENDED','测试已关闭或已到期，请从后台重新打开。',409)

// The issuer keeps its stock row unsold. A separate checkout store prevents
// any test credential, attempt or browser history from reaching the buyer.
export class StockTrials {
  constructor(service,store,stockLock) {
    this.issuer=service
    this.store=store
    this.stockLock=stockLock
    this.busy=new Set()
    this.checkout=new RedemptionService({store,partner:service.partner,linkPartner:service.links?.partner,
      vault:service.vault,publicOrigin:service.publicOrigin,mixed:true,mock:service.mock})
    store.run("CREATE TABLE IF NOT EXISTS stock_trials(card_id TEXT PRIMARY KEY, lease TEXT NOT NULL UNIQUE, revision INTEGER NOT NULL, phase TEXT NOT NULL, actor TEXT NOT NULL, started INTEGER NOT NULL, expires INTEGER NOT NULL)")
  }
  copyStock(c) {
    const now=Date.now()
    this.store.run("INSERT INTO cards(id,fingerprint,code_enc,source_hash,source_enc,reference,label,created_at,updated_at,source_provider,provider_basis,product_id,sku_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)",
      c.id,c.fingerprint,c.code_enc,c.source_hash,c.source_enc,'trial:'+c.id,c.label,now,now,c.source_provider,c.provider_basis,c.product_id,c.sku_id)
  }
  discard(cardID) {
    const partner=this.store.latestPartnerRedemption(cardID)
    if(partner)this.checkout.links?.checks?.delete(partner.id)
    this.store.transaction(()=>{
      this.store.run('DELETE FROM attempts WHERE card_id=? AND submitted_at IS NULL',cardID)
      this.store.run('DELETE FROM partner_redemptions WHERE card_id=?',cardID)
      this.store.run('DELETE FROM cards WHERE id=?',cardID)
    })
  }
  // Each provider persists its submit intent before sending a charge. Those
  // markers survive a crash between the submit and the stock reconciliation.
  outcome(cardID) {
    const order=this.store.latestPartnerRedemption(cardID)
    const attempt=this.store.get('SELECT state,submitted_at FROM attempts WHERE card_id=?',cardID)
    const c=this.store.get('SELECT status,credit_status FROM cards WHERE id=?',cardID)
    if(c?.status==='completed'||order?.state==='succeeded'||attempt?.state==='completed')return 'consume'
    if(c?.status==='failed'||c?.credit_status||order?.exposed_at)return 'review'
    if(attempt?.submitted_at || (order && (this.checkout.links.data(order).submission_generation>0 ||
         !['awaiting_customer','link_pending'].includes(order.state))))return 'processing'
    return null
  }
  async settle(row) {
    const phase=this.outcome(row.card_id)
    if(!phase || phase===row.phase || row.phase==='spent')return
    if(phase==='consume'){
      if(row.phase!=='processing')row=this.move(row,'processing')
      if(await this.lock(row,'consume')!=='ok')return
      this.move(row,'spent')
      this.issuer.store.audit('stock_trial_consumed',row.card_id)
    }else{
      this.move(row,phase)
      this.issuer.store.audit('stock_trial_'+phase,row.card_id)
    }
  }
  async request(action,input,device) {
    const c=this.issuer.card(input.code)
    const row=this.row(c.id)
    if(!row || c.status!=='inventory' || c.order_id || c.revoked_at)throw ended()
    const receipt=['partner-link','result-by-code'].includes(action) && ['processing','spent'].includes(row.phase)
    if(!receipt && (!this.view(c.id).enabled || this.outcome(c.id))){
      await this.tick()
      throw ended()
    }
    if(this.busy.has(c.id))throw conflict()
    this.busy.add(c.id)
    try {
      let result
      if(action==='partner-link' && !receipt)result=checkoutView(await this.checkout.preview(input.code,device))
      else if(receipt || action==='result-by-code')result=checkoutView(await this.checkout.recover(input.code,device))
      else if(['partner-check','partner-check-status','partner-confirm'].includes(action)){
        result=c.source_provider==='legacy'?await cdkCheckout(this.checkout,action,input,device):
          await this.checkout.links[{'partner-check':'check','partner-check-status':'checkStatus','partner-confirm':'confirm'}[action]](input,device)
      }else throw ended()
      if(!receipt && action!=='partner-confirm' && (!this.view(c.id).enabled || row.lease!==this.row(c.id)?.lease))throw ended()
      return {...result,stock_trial:{expires_at:row.expires}}
    }catch(error){
      if(action==='partner-link' && error.code==='CARD_UNAVAILABLE' && this.row(c.id)?.phase==='open'){
        this.move(row,'review')
        this.issuer.store.audit('stock_trial_review',c.id)
      }
      throw error
    }finally{
      this.busy.delete(c.id)
      await this.tick()
    }
  }
  async tick(){
    if(this.sweeping)return this.sweeping
    this.sweeping=this.sweep()
    try{await this.sweeping}finally{this.sweeping=null}
  }
  async sweep(){
    for(const {card_id} of this.store.all("SELECT card_id FROM stock_trials WHERE phase IN ('holding','open','closing','processing')")){
      let row=this.row(card_id)
      if(!row || !['holding','open','closing','processing'].includes(row.phase))continue
      if(this.busy.has(row.card_id))continue
      if(this.outcome(row.card_id)){
        await this.settle(row)
        continue
      }
      if(row.phase==='processing')continue
      if(row.phase==='holding' && Date.now()-row.started<30000)continue
      if(row.phase==='open' && this.view(row.card_id).enabled)continue
      if(row.phase!=='closing'){
        row=this.move(row,'closing')
        this.issuer.store.audit('stock_trial_expired',row.card_id)
      }
      await this.finish(row)
    }
  }
  async reconcile() {
    await this.tick()
    for(const row of this.store.all("SELECT card_id FROM stock_trials WHERE phase='processing'")){
      const cardID=row.card_id
      if(this.busy.has(cardID))continue
      const attempt=this.store.get('SELECT * FROM attempts WHERE card_id=?',cardID)
      if(attempt?.submitted_at)await this.checkout.pollRecord(attempt)
      const partner=this.store.latestPartnerRedemption(cardID)
      if(partner)await this.checkout.links.read(partner)
    }
    await this.tick()
  }
  row(cardID) {return this.store.get('SELECT * FROM stock_trials WHERE card_id=?',cardID)}
  blocks(cardID) {const row=this.row(cardID);return !!row && !['off','holding'].includes(row.phase)}
  view(cardID) {
    const row=this.row(cardID), server_time=Date.now()
    const enabled=row?.phase==='open' && server_time>=row.started && server_time<row.expires
    return {enabled,phase:row?.phase==='open'&&!enabled?'closing':row?.phase||'off',
      revision:String(row?.revision??0),server_time,expires_at:enabled?row.expires:0}
  }
  move(row,phase) {
    const saved=this.store.get('UPDATE stock_trials SET phase=?,revision=revision+1 WHERE card_id=? AND lease=? AND revision=? RETURNING *',
      phase,row.card_id,row.lease,row.revision)
    if(!saved)throw conflict()
    return saved
  }
  async lock(row,action) {
    const card=this.issuer.store.get('SELECT product_id,sku_id,source_provider FROM cards WHERE id=?',row.card_id)
    if(!card)throw conflict()
    return this.stockLock({action,lease:row.lease,card_id:row.card_id,expires:row.expires,...card})
  }
  async change(input,actor,cardID) {
    if(!actor || input.card_id!==cardID || input.confirmed!==true)throw conflict()
    const current=this.view(cardID)
    if(input.expected_state!==current.revision)throw conflict()
    const old=this.row(cardID)
    if(input.status==='stock_trial_on') {
      if(current.phase!=='off')throw conflict()
      const c=this.issuer.store.get("SELECT * FROM cards WHERE id=? AND status='inventory' AND order_id=0 AND attempt_id IS NULL AND revoked_at=0 AND credit_status=''",cardID)
      if(!c || !c.reference.startsWith('stock:'))throw conflict()
      this.issuer.routing.require(c)
      const now=Date.now()
      const row=this.store.get("INSERT INTO stock_trials(card_id,lease,revision,phase,actor,started,expires) VALUES(?,?,1,'holding',?,?,?) ON CONFLICT(card_id) DO UPDATE SET lease=excluded.lease,revision=stock_trials.revision+1,phase='holding',actor=excluded.actor,started=excluded.started,expires=excluded.expires WHERE stock_trials.phase='off' RETURNING *",cardID,id(),actor,now,now+ttl)
      if(!row)throw conflict()
      const held=await this.lock(row,'hold')
      if(held==='conflict'){this.move(row,'off');throw conflict()}
      if(held!=='ok' || Date.now()>=row.expires)throw conflict()
      if(!this.issuer.store.get("SELECT id FROM cards WHERE id=? AND status='inventory' AND order_id=0 AND attempt_id IS NULL AND revoked_at=0 AND credit_status=''",cardID)){
        await this.finish(this.move(row,'closing'))
        throw conflict()
      }
      this.store.transaction(()=>{
        this.copyStock(c)
        return this.move(row,'open')
      })
      this.issuer.store.audit('stock_trial_on',cardID,actor)
    }else if(input.status==='stock_trial_off' && current.enabled){
      if(this.outcome(cardID))throw conflict()
      this.move(old,'closing')
      this.issuer.store.audit('stock_trial_off',cardID,actor)
      await this.tick()
    }else throw conflict()
    return {id:cardID,trial:this.view(cardID)}
  }
  async finish(row) {
    if(this.outcome(row.card_id))throw conflict()
    this.discard(row.card_id)
    if(await this.lock(row,'release')!=='ok')throw conflict()
    this.move(row,'off')
  }
}
