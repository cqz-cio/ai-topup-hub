import { creditPoints, checkCreditDelivery, sameCreditOrder, phOffer, requireCreditOffer, checkCdkAccount, requireCreditAuthorization, consistentReceipt } from './codex-credits.mjs';
import { Problem, id, newCard, normalizeCard, maskedCard, maskedEmail, credential, terminal, safeURL } from './security.mjs';
import { parseDelivery, customerDelivery } from './delivery.mjs';
import { applyOrderSites } from './delivery-source.mjs';
import { cdkCheckLifetime } from './cdk-checkout.mjs';
import { CardManagement } from './management.mjs';
import { CardRouting } from './card-routing.mjs';
import { knownUsed, blockSpentCharge, orderWithCardUse, creditPendingMessage } from './card-use.mjs';
import { PartnerLinks } from './partner-links.mjs';
import { PartnerOrders } from './partner-orders.mjs';
import { preflightDetails, preflightRestriction, legacyBlockedSummary } from './preflight-details.mjs';

const active = s => ['submitting','queued','processing','uncertain'].includes(s);
const string = (v,n=120) => typeof v==='string'?v.slice(0,n):null;
const productName = v => ['gpt','grok','claude','x'].includes(v)?v:'unknown';
const email = v => typeof v==='string' && /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v) ? v.slice(0,254) : null;
function sessionEmail(session) {
  try {
    const doc=JSON.parse(session);
    const token=doc?.sessionToken||doc?.session_token;
    return typeof token==='string' && token.trim() ? email(doc.user?.email) : null;
  } catch { return null; }
}
const nullableBoolean = v => typeof v==='boolean'?v:null;
const amount = v => (typeof v==='number' && Number.isFinite(v)) || (typeof v==='string' && /^-?\d+(\.\d+)?$/.test(v)) ? v : null;
const dateValue = v => typeof v==='number' && Number.isFinite(v) ? v : string(v,80);
const blockingReasons = {
  subscription:'预检提示原订阅需要处理，请处理后重新核验，或更换账号。',
  plan_tier:'当前账号已有同档或更高套餐，暂时无法使用这张开通卡。请在原订阅结束后重新核验，或更换账号。',
  unverified_plan:'未能核对账号当前的套餐，请重新核验或更换账号。',
  unavailable:'本次预检未允许这张卡向该账号充值，请更换账号或联系客服核对。',
};

function verifiedPlanMismatch(card,details) {
  return details.active===true && (details.active_until==null || details.active_until>Date.now())
    && preflightRestriction({},card,details)==='plan_tier';
}

export class RedemptionService {
  constructor({store,vault,partner,publicOrigin,mock=false,linkPartner=null,mixed=false,prefixes={}}) {
    this.store=store; this.vault=vault; this.partner=partner; this.publicOrigin=publicOrigin; this.mock=mock; this.polls=new Map();
    const fingerprint=vault.hash('key','paiplus-key-check'), saved=store.get("SELECT value FROM meta WHERE key='key_fingerprint'");
    if(saved && saved.value!==fingerprint)throw new Error('Master key does not match this database');
    store.run("INSERT OR IGNORE INTO meta(key,value) VALUES('key_fingerprint',?)",fingerprint);
    const mode=mock?'mock':'live', priorMode=store.get("SELECT value FROM meta WHERE key='mode'");
    if(priorMode && priorMode.value!==mode)throw new Error('Use separate databases for mock and live modes');
    store.run("INSERT OR IGNORE INTO meta(key,value) VALUES('mode',?)",mode);
    store.run("UPDATE attempts SET state='uncertain',session_enc='' WHERE state='submitting'");
    store.run("UPDATE attempts SET state='preview_failed',session_enc='',preflight_enc='',confirmation_hash='' WHERE state IN ('preparing','checking')");
    this.expire();
    // Old previews did not save the card's flow. Require one fresh card and
    // account check before any of their unused GPT confirmations can be used.
    store.transaction(()=>{
      if(!store.run("INSERT OR IGNORE INTO meta(key,value) VALUES('gpt_opening_tiers_v1','1')").changes)return;
      for(const a of store.all("SELECT id,data_enc FROM attempts WHERE submitted_at IS NULL AND state IN ('preview','checked','blocked')")){
        if(this.data(a).product==='gpt')this.update(a,'preview_failed',{email:null,current_plan:null,has_active_subscription:null,restriction:null,blocked:false,confirmation:null},
          {token_enc:'',session_enc:'',preflight_enc:'',confirmation_hash:'',checked_at:null});
      }
    });
    this.management=new CardManagement(this);
    this.links=linkPartner?(linkPartner.protocol===2?new PartnerOrders(this,linkPartner):new PartnerLinks(this,linkPartner)):null;
    this.routing=new CardRouting(this,{mixed,defaultProvider:linkPartner?'wudi':'legacy',prefixes});
    this.routing.restoreHistory();
  }
  expire() {
    this.links?.expire?.();
    this.store.run("UPDATE attempts SET session_enc='',preflight_enc='',confirmation_hash='',state='preview' WHERE state='checked' AND checked_at<=?",Date.now()-cdkCheckLifetime);
  }
  data(a) { return a?.data_enc?JSON.parse(this.vault.decrypt(a.data_enc)):{}; }
  update(a,state,data={},extra={}) {
    const allowed = new Set(['token_enc','preflight_enc','session_enc','confirmation_hash','checked_at','submitted_at','last_poll']);
    const patch={state,data_enc:this.vault.encrypt(JSON.stringify({...this.data(a),...data})),updated_at:Date.now(),...extra};
    for(const k of Object.keys(extra))if(!allowed.has(k))throw new Error('Invalid attempt update');
    this.store.run(`UPDATE attempts SET ${Object.keys(patch).map(k=>`${k}=?`).join(',')},revision=revision+1 WHERE id=?`,...Object.values(patch),a.id);
    return this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
  }
  view(a,owned=true,showAccount=false) {
    const d=this.data(a), c=this.store.get('SELECT * FROM cards WHERE id=?',a.card_id);
    if(['revoked','revoking','invalid'].includes(c.status))return {attempt_id:a.id,state:c.status,code:maskedCard(this.vault.decrypt(c.code_enc)),confirmation:null,submitted:!!a.submitted_at,message:c.status==='revoked'?'该本站卡密已销毁，不能继续兑换。':c.status==='revoking'?'该卡密正在销毁核验，暂不能兑换。':'该卡密已失效，请联系客服。'};
    return orderWithCardUse(c,{attempt_id:a.id,...(this.routing?.mixed?{provider:'legacy'}:{}),state:a.state,code:maskedCard(this.vault.decrypt(c.code_enc)),product:d.product||'unknown',plan:d.plan||null,
      country:d.country||null,currency:d.currency||null,...(d.require_plus_promo?{require_plus_promo:true}:{}),email:owned&&showAccount?d.email||null:maskedEmail(d.email),current_plan:d.current_plan||null,
      has_active_subscription:d.has_active_subscription??null,blocked:!!d.blocked,
      blocking_reason:d.blocked?(blockingReasons[d.restriction] || blockingReasons.unavailable):null,
      confirmation:a.state==='checked' && owned && a.confirmation_hash?d.confirmation:null,
      message:terminal(a.state)?(a.state==='completed'?'充值已完成。':'本次充值未完成，请联系客服核对。'):a.state==='uncertain'?'提交结果待确认，正在查询原记录，请勿重新兑换。':a.state==='blocked'?'本次账号预检未通过。':active(a.state)?'已提交，正在确认充值结果。':null,
      created_at:a.created_at,updated_at:a.updated_at,submitted:!!a.submitted_at,recover_by_code:!owned});
  }
  card(value) {
    const code=normalizeCard(value), c=this.store.get('SELECT * FROM cards WHERE fingerprint=?',this.vault.hash('card',code));
    if(!c)throw new Problem('CARD_NOT_FOUND','未找到这张本站卡密，请核对订单交付内容。',404);
    return c;
  }
  attempt(attemptID,device) {
    const a=this.store.get('SELECT * FROM attempts WHERE id=? AND device_hash=?',String(attemptID||''),this.vault.hash('device',device));
    if(!a && this.links && this.store.get('SELECT id FROM partner_redemptions WHERE id=? AND device_hash=?',String(attemptID||''),this.vault.hash('device',device)))throw new Problem('EXTERNAL_CONFIRMATION','请通过该卡原订单完成确认。',409);
    if(!a)throw new Problem('ATTEMPT_NOT_FOUND','兑换记录不存在，请使用原卡密恢复进度。',404);
    return a;
  }
  device(a) { return this.vault.decrypt(a.device_enc); }
  assertUsable(c) {
    if(c.status==='inventory')throw new Problem('CARD_DISABLED','库存卡密待订单交付。',409);
    if(c.status==='revoked')throw new Problem('CARD_REVOKED','该本站卡密已销毁，不能继续兑换。',409);
    if(c.status==='revoking')throw new Problem('CARD_REVOKING','该卡密正在销毁核验，暂不能兑换。',409);
    if(c.status==='invalid')throw new Problem('CARD_INVALID','该卡密已失效，请联系客服。',409);
    if(c.status==='disabled')throw new Problem('CARD_DISABLED','该卡密已停用，请联系客服。',409);
  }
  _issue(reference,source,label='',station='',basis='import') {
    if(typeof reference!=='string' || !reference.trim() || reference.length>200 || typeof source!=='string' || !/^[A-Za-z0-9_-]{8,256}$/.test(source) || source.toUpperCase().startsWith('PAIPLUS-')) throw new Problem('IMPORT_INVALID','来源编号或源头卡密格式不正确。');
    const hash=this.vault.hash('source',source), existing=this.store.get('SELECT * FROM cards WHERE reference=?',reference);
    let route=this.routing.identify(source,station,basis);
    if(existing) {
      if(existing.source_hash!==hash)throw new Problem('REFERENCE_CONFLICT','来源编号已对应另一张卡密。',409);
      if(existing.provider_basis==='conflict')this.routing.require(existing);
      if(route)this.routing.bind(existing,route);
      return {id:existing.id,code:this.vault.decrypt(existing.code_enc),reference:existing.reference};
    }
    if(!route && !this.routing.mixed)route={provider:this.routing.defaultProvider,basis:'single_provider'};
    if(!route)throw new Problem('CARD_ROUTE_REVIEW','交付缺少可确认的兑换站，保留原交付等待核对。',422);
    if(this.store.get('SELECT id FROM cards WHERE source_hash=?',hash))throw new Problem('SOURCE_DUPLICATE','该源头卡密已经生成过本站码。',409);
    const code=newCard(), cardID=id(), now=Date.now();
    this.store.run('INSERT INTO cards(id,fingerprint,code_enc,source_hash,source_enc,reference,label,created_at,updated_at,source_provider,provider_basis) VALUES(?,?,?,?,?,?,?,?,?,?,?)',cardID,this.vault.hash('card',code),this.vault.encrypt(code),hash,this.vault.encrypt(source),reference,String(label).slice(0,120),now,now,route.provider,route.basis);
    this.store.audit('issue',cardID);
    return {id:cardID,code,reference};
  }
  issue(rows) {
    if(!Array.isArray(rows) || !rows.length || rows.length>100)throw new Problem('IMPORT_LIMIT','每批导入 1–100 张卡密。');
    if(rows.some(row => typeof row?.reference === 'string' && row.reference.startsWith('stock:')))throw new Problem('IMPORT_INVALID','该来源编号保留给商城映射库存。');
    if(new Set(rows.map(r=>r?.reference)).size!==rows.length || new Set(rows.map(r=>r?.source_code)).size!==rows.length)throw new Problem('IMPORT_DUPLICATE','同一批中存在重复来源编号或卡密。');
    return this.store.transaction(()=>rows.map(r=>this._issue(r.reference,r.source_code,r.label,r.provider)));
  }
  deliver({reference,payload,quantity,metadata,source_order_payload}) {
    if(typeof reference!=='string' || reference.length>150 || !reference || typeof payload!=='string' || Buffer.byteLength(payload)>200000 || !Number.isSafeInteger(quantity) || quantity<1 || quantity>100)throw new Problem('DELIVERY_INVALID','交付参数不完整。');
    const points=creditPoints(metadata);
    const parse=points ? (body,n)=>parseDelivery(body.replace(/(^|[\s|｜;；])兑换码\s*[：:]/g,'$1卡密：'),n) : parseDelivery;
    const records=applyOrderSites(parse(payload,quantity),source_order_payload,parse);
    checkCreditDelivery(metadata,reference,records);
    if(!this.routing.mixed && records.some(row=>row.provider && row.provider!==this.routing.defaultProvider))
      throw new Problem('CARD_ROUTE_REVIEW','该交付的兑换站尚未启用，请核对原订单。',409);
    if(metadata!==undefined && (!metadata || typeof metadata!=='object' || ['order_id','product_id','sku_id'].some(k=>!Number.isSafeInteger(metadata[k])||metadata[k]<1) || typeof metadata.order_no!=='string' || metadata.order_no.length>100 || typeof metadata.product_name!=='string' || metadata.product_name.length>120 || reference!==`shop:${Number(reference.split(':')[1])}:order:${metadata.order_id}`))throw new Problem('DELIVERY_INVALID','交付订单信息不匹配。');
    return this.store.transaction(()=>{
      const fingerprint=this.vault.hash('delivery',payload), old=this.store.get('SELECT * FROM deliveries WHERE reference=?',reference);
      if(old && old.fingerprint!==fingerprint)throw new Problem('DELIVERY_CONFLICT','同一交付编号的源头内容发生变化。',409);
      const cards=records.map(({source,provider,basis},i)=>this._issue(`${reference}:${i+1}`,source,'',provider,basis||'delivery'));
      if(old) for(const [i,card] of cards.entries()) {
        const original=this.store.get('SELECT * FROM cards WHERE id=?',card.id);
        sameCreditOrder(original,metadata,records[i].provider);
      }
      if(metadata)for(const c of cards)this.store.run('UPDATE cards SET order_id=?,order_no=?,product_id=?,sku_id=?,label=? WHERE id=? AND (order_id=0 OR order_id=?)',metadata.order_id,metadata.order_no,metadata.product_id,metadata.sku_id,metadata.product_name,c.id,metadata.order_id);
      this.store.run('INSERT OR IGNORE INTO deliveries(reference,fingerprint,card_ids) VALUES(?,?,?)',reference,fingerprint,JSON.stringify(cards.map(c=>c.id)));
      return customerDelivery(cards.map((c,i)=>({code:c.code,...(records[i].account?{account:records[i].account}:{})})),this.publicOrigin);
    });
  }
  async preview(value,device) {
    this.expire();
    const c=this.card(value);
    this.assertUsable(c);
    if(this.routing.require(c)==='wudi')return this.links.prepare(value,device);
    let a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
    if(!a?.submitted_at)blockSpentCharge(c);
    if(a) {
      const deviceHash=this.vault.hash('device',device), owned=a.device_hash===deviceHash;
      if(a.submitted_at || active(a.state) || terminal(a.state))return this.view(await this.pollRecord(a),owned);
      if(c.status!=='ready')throw new Problem('CARD_IN_USE','该卡密已使用或正在充值，请查询原记录。',409);
      if(owned) {
        if(a.state!=='preview_failed')return this.view(a);
        a=this.update(a,'preparing',{}, {token_enc:'',preflight_enc:'',session_enc:'',confirmation_hash:''});
      } else {
        // device_hash owns the local check. Keep device_enc and request_id for the partner.
        a=this.store.get(`UPDATE attempts SET device_hash=?, state='preparing', data_enc='',
          token_enc='', preflight_enc='', session_enc='', confirmation_hash='', checked_at=NULL,
          revision=revision+1, updated_at=?
          WHERE id=? AND revision=? AND submitted_at IS NULL
            AND state IN ('preview','preview_failed','checked','blocked')
            AND EXISTS (SELECT 1 FROM cards WHERE id=? AND attempt_id=attempts.id AND status='ready')
          RETURNING *`,deviceHash,Date.now(),a.id,a.revision,c.id);
        if(!a)throw new Problem('CARD_BUSY','卡密正在核验，请稍后重新验证。',409);
      }
    } else {
      const now=Date.now(), attemptID=id();
      this.store.transaction(()=>{
        const current=this.store.get('SELECT attempt_id,status FROM cards WHERE id=?',c.id);
        if(current.attempt_id || current.status!=='ready')throw new Problem('CARD_BUSY','卡密正在处理，请稍后恢复进度。',409);
        this.store.run('INSERT INTO attempts(id,card_id,device_hash,device_enc,request_id,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)',attemptID,c.id,this.vault.hash('device',device),this.vault.encrypt(device),'pai-'+id(),'preparing',now,now);
        this.store.run('UPDATE cards SET attempt_id=? WHERE id=?',attemptID,c.id);
      });
      a=this.store.get('SELECT * FROM attempts WHERE id=?',attemptID);
    }
    try {
      const code=this.vault.decrypt(c.source_enc);
      const data=await this.partner.call('preview',{code},this.device(a));
      if(data?.cdk_code!=null && data.cdk_code!==code)throw new Problem('UPSTREAM_RESPONSE','未能核对这张卡的预览结果。',502);
      if(data?.used===true || data?.can_resubmit===false || ['used','processing','queued','disabled','expired','invalid','revoked'].includes(data?.status))
        throw new Problem('CARD_UNAVAILABLE','该卡密当前不可用，请查询原记录。',409);
      if(typeof data?.redemption_token!=='string' || !data.redemption_token.trim() || data.redemption_token.length>2048 || productName(data.product)==='unknown')throw new Problem('PREVIEW_UNSUPPORTED','源头未返回可支持的商品信息，请联系客服核对。',422);
      const points=creditPoints(c);
      if(points) requireCreditOffer(points,data.product==='gpt' ? phOffer(data) : null);
      a=this.update(a,'preview',{...(points ? {creditPoints:points} : {}),product:productName(data.product),plan:points ? 'Codex '+points+' 点数充值' : string(data.plan,80),require_plus_promo:data.require_plus_promo===true,plan_flow:string(data.plan_flow,80),country:string(data.payment_country,10),currency:string(data.payment_currency,10)}, {token_enc:this.vault.encrypt(data.redemption_token)});
      return this.view(a);
    } catch(e) { this.update(a,'preview_failed'); throw e; }
  }
  async matchingBilling(session,account,a,reserveBilling) {
    if(!account || !reserveBilling)return null;
    try {
      reserveBilling();
      const bill=await this.partner.call('billing',{token_input:session},this.device(a),{timeout:4500});
      return email(bill?.summary?.email)?.toLowerCase()===account.toLowerCase()?bill:null;
    } catch { return null; }
  }
  clearAccountCheck(a) {
    return this.update(a,'preview',{email:null,current_plan:null,has_active_subscription:null,restriction:null,blocked:false,confirmation:null},
      {preflight_enc:'',session_enc:'',confirmation_hash:'',checked_at:null});
  }
  async preflight(attemptID,session,device,reserveBilling,legacy=false,readOnlyOnError=false) {
    this.expire(); session=credential(session);
    let a=this.attempt(attemptID,device);
    if(!['preview','checked','blocked'].includes(a.state))throw new Problem('WRONG_STEP','请先验证卡密，处理中不能更换账号。',409);
    const c=this.store.get('SELECT * FROM cards WHERE id=?',a.card_id);
    this.assertUsable(c);
    this.routing.require(c,'legacy');
    blockSpentCharge(c);
    if(c.status!=='ready')throw new Problem('CARD_IN_USE','该卡密已使用或正在充值，请查询原记录。',409);
    if(!this.store.run("UPDATE attempts SET state='checking',session_enc='',preflight_enc='',confirmation_hash='',revision=revision+1 WHERE id=? AND revision=?",a.id,a.revision).changes)throw new Problem('BUSY','账号正在核验，请稍后。',409);
    a=this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
    try {
      const cardData=this.data(a), product=cardData.product,points=creditPoints(c);
      requireCreditOffer(points,cardData.creditPoints);
      let data,bill;
      try {
        data=await this.partner.call('preflight',{code:this.vault.decrypt(c.source_enc),redemption_token:this.vault.decrypt(a.token_enc),credential:{mode:'session',session}},this.device(a));
      } catch(e) {
        const readOnly=readOnlyOnError && e.permitsSeparateBilling===true;
        if(product!=='gpt' || !reserveBilling || (e.code!=='UPSTREAM_REJECTED' && !readOnly))throw e;
        bill=await this.matchingBilling(session,sessionEmail(session),a,reserveBilling);
        if(!bill)throw e;
        if(readOnly){
          // Only this response gets the account and billing details. A future recharge needs a new check.
          const pending=this.clearAccountCheck(a);
          const details=preflightDetails({},bill);
          return {...this.view(pending),subscription_only:true,email:email(bill.summary.email),
            preflight_details:details,plan_mismatch:verifiedPlanMismatch(cardData,details)};
        }
        // A verified billing identity may explain a rejected check. It cannot authorize a charge.
        data={email:bill.summary.email,can_redeem:false};
      }
      if(!data || (data.cdk_code!=null && data.cdk_code!==this.vault.decrypt(c.source_enc)) ||
          (data.can_redeem!=null && typeof data.can_redeem!=='boolean') || data.uncertain===true ||
          (data.preflight_token!=null && (typeof data.preflight_token!=='string' || data.preflight_token.length>65536)))
        throw new Problem('UPSTREAM_RESPONSE','未能核对本次账号预检。',502);
      let details=preflightDetails(data,bill||{});
      const restriction=preflightRestriction(data,cardData,details), blocked=restriction!==null;
      let account=email(data.email||data.account_email);
      if(!blocked && product==='gpt' && account) {
        let supplied;
        try { supplied=email(JSON.parse(session)?.user?.email); } catch {}
        if(supplied && account.toLowerCase()!==supplied.toLowerCase())
          throw new Problem('ACCOUNT_CHECK_MISMATCH','预检账号与本次提交的账号不一致，请重新核对。',409);
      }
      const ticket=string(data.preflight_token,65536);
      if(!blocked && (!account || (product!=='grok' && !ticket?.trim())))throw new Problem('PREFLIGHT_INCOMPLETE','未能完整核对账号，请重新核验或联系客服。',422);
      if(!bill && product==='gpt' && reserveBilling && (!legacy || blocked)
        && (!account || Object.values(details).includes(null) || /^(?:chatgpt[\s_-]*)?pro$/i.test(details.current_plan))) {
        bill=await this.matchingBilling(session,account || (blocked && sessionEmail(session)),a,reserveBilling);
        if(bill){
          account=account || email(bill.summary.email);
          details=preflightDetails(data,bill);
        }
      }
      if(points && !blocked) checkCdkAccount(points,details,data);
      const confirmation=blocked?null:id();
      a=this.update(a,blocked?'blocked':'checked',{email:account,current_plan:details.current_plan,has_active_subscription:details.active,restriction,blocked,confirmation,
        ...(points ? {creditCheck:blocked?null:{points,until:details.active_until}} : {})},
        {preflight_enc:blocked?'':this.vault.encrypt(ticket),session_enc:!blocked && product==='grok'?this.vault.encrypt(session):'',confirmation_hash:blocked?'':this.vault.hash('confirmation',confirmation),checked_at:Date.now()});
      // Only the fresh check receives detailed billing. History and recovery use the normal view.
      const result={...this.view(a,true,true),preflight_details:details};
      if(blocked && restriction!=='subscription')result.plan_mismatch=verifiedPlanMismatch(cardData,details);
      if(legacy && product==='gpt' && blocked)result.blocking_reason=legacyBlockedSummary(result.blocking_reason,account,details);
      return result;
    } catch(e) {
      this.clearAccountCheck(a);
      if(e.code==='UPSTREAM_REJECTED')throw new Problem(e.code,'本次账号预检未通过，请核对账号凭证与充值套餐后重试。',422);
      if(['UPSTREAM_ERROR','UPSTREAM_NETWORK','UPSTREAM_RESPONSE'].includes(e.code)){
        throw new Problem(e.code,'本次账号核验未完成，尚未提交充值。请稍后重新粘贴完整 Session，再核验账号。',502);
      }
      throw e;
    }
  }
  async redeem(attemptID,confirmation,confirmed,device) {
    this.expire(); let a=this.attempt(attemptID,device);
    if(active(a.state)||terminal(a.state))return this.view(a);
    if(confirmed!==true || !confirmation || a.state!=='checked' || !a.confirmation_hash || a.confirmation_hash!==this.vault.hash('confirmation',confirmation))throw new Problem('CONFIRM_REQUIRED','请重新核验并确认本次账号与套餐。',409);
    const c=this.store.get('SELECT * FROM cards WHERE id=?',a.card_id);
    this.assertUsable(c);
    this.routing.require(c,'legacy');
    blockSpentCharge(c);
    if(c.status!=='ready')throw new Problem('CARD_IN_USE','该卡密已使用或正在充值，请查询原记录。',409);
    const points=creditPoints(c);
    if(points){
      const proof=this.data(a);
      requireCreditOffer(points,proof.creditPoints);
      requireCreditAuthorization(points,proof.creditCheck,a.checked_at);
    }
    this.store.transaction(()=>{
      const current=this.store.get('SELECT * FROM cards WHERE id=?',c.id);
      this.assertUsable(current);
      this.routing.require(current,'legacy');
      blockSpentCharge(current);
      if(current.status!=='ready')throw new Problem('CARD_IN_USE','卡密已被锁定，请查询原记录。',409);
      if(!this.store.run("UPDATE attempts SET state='submitting',submitted_at=?,updated_at=?,revision=revision+1 WHERE id=? AND state='checked' AND revision=?",Date.now(),Date.now(),a.id,a.revision).changes)throw new Problem('BUSY','兑换已经提交，请查询原记录。',409);
      this.store.run("UPDATE cards SET status='processing',updated_at=? WHERE id=?",Date.now(),c.id);
      this.store.audit('submit',a.id);
    });
    a=this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
    const request={redemption_token:this.vault.decrypt(a.token_enc),client_request_id:a.request_id};
    if(this.data(a).product==='grok')request.credential={mode:'session',session:this.vault.decrypt(a.session_enc)};
    else request.preflight_token=this.vault.decrypt(a.preflight_enc);
    // The request now owns the short-lived credential; it must not remain on disk
    // while the upstream is slow, disconnected, or the process is interrupted.
    this.store.run("UPDATE attempts SET session_enc='',preflight_enc='',confirmation_hash='' WHERE id=?",a.id);
    try {
      const response=await this.partner.call('redeem',request,this.device(a));
      return this.view(this.setResult(a,response));
    } catch {
      a=this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
      return this.view(terminal(a.state)?a:this.update(a,'uncertain',{}, {session_enc:'',preflight_enc:'',confirmation_hash:''}));
    }
  }
  setResult(a,response) {
    // A late submit/poll response cannot replace an already known terminal result.
    a=this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
    if(terminal(a.state))return a;
    const card=this.store.get('SELECT * FROM cards WHERE id=?',a.card_id);
    if(!card || card.source_provider!=='legacy' || card.attempt_id!==a.id || !a.submitted_at)return a;
    // A receipt can omit correlation fields. If echoed, they must agree with
    // the original submission. Contradictions are never proof of credit.
    const checked=this.data(a).email;
    const consistent=this.matchesReceipt(card,response) &&
      (response.client_request_id==null || response.client_request_id===a.request_id) &&
      (response.redemption_token==null || response.redemption_token===this.vault.decrypt(a.token_enc)) &&
      (response.account_email==null || !checked || email(response.account_email)?.toLowerCase()===checked.toLowerCase());
    const status=!consistent?'uncertain':terminal(response.status)?response.status:['queued','processing'].includes(response.status)?response.status:'uncertain';
    return this.store.transaction(()=>{
      if(this.store.get('SELECT source_provider FROM cards WHERE id=?',a.card_id)?.source_provider!=='legacy')return a;
      const result=this.update(a,status,{email:checked||(consistent?email(response.account_email):null)}, {session_enc:'',preflight_enc:'',confirmation_hash:'',last_poll:Date.now()});
      this.store.run('UPDATE cards SET status=?,updated_at=? WHERE id=?',status==='completed'?'completed':terminal(status)?'failed':'processing',Date.now(),a.card_id);
      if(status==='completed')this.store.recordCardUse(card,true);
      return result;
    });
  }
  matchesReceipt(card,response) {
    return !!response && consistentReceipt(creditPoints(card),response) && (response.uncertain==null || response.uncertain===false) &&
      (response.cdk_code==null || response.cdk_code===this.vault.decrypt(card.source_enc));
  }
  async pollRecord(a) {
    if(!active(a.state) || Date.now()-a.last_poll<2800)return a;
    if(this.store.get('SELECT source_provider FROM cards WHERE id=?',a.card_id)?.source_provider!=='legacy')return a;
    if(this.polls.has(a.id))return this.polls.get(a.id);
    const promise=(async()=>{
      try {
        this.store.run('UPDATE attempts SET last_poll=? WHERE id=?',Date.now(),a.id);
        let data;
        try { data=await this.partner.call('result',{token:this.vault.decrypt(a.token_enc)},this.device(a)); }
        catch(error) {
          if(error.status!==404)throw error;
          const card=this.store.get('SELECT * FROM cards WHERE id=?',a.card_id);
          this.routing.require(card,'legacy');
          data=await this.partner.call('result-by-code',{code:this.vault.decrypt(card.source_enc)},this.device(a));
        }
        return this.setResult(a,data);
      } catch {
        // Missing or failed queries do not prove the original submission failed.
        return this.store.get('SELECT * FROM attempts WHERE id=?',a.id);
      } finally { this.polls.delete(a.id); }
    })();
    this.polls.set(a.id,promise); return promise;
  }
  async result(attemptID,device) {
    if(this.links && this.store.get('SELECT id FROM partner_redemptions WHERE id=?',String(attemptID||'')))return this.links.result(attemptID,device);
    return this.view(await this.pollRecord(this.attempt(attemptID,device)));
  }
  // The server also reconciles after the buyer closes the page. It only queries;
  // it never replays a submitted charge or creates another request ID.
  async reconcile() {
    if(this.reconciling)return this.reconciling;
    this.reconciling=(async()=>{
      const now=Date.now();
      const pending=this.store.all("SELECT a.* FROM attempts a JOIN cards c ON c.id=a.card_id WHERE c.source_provider='legacy' AND a.state IN ('queued','processing','uncertain') AND ?-a.last_poll > CASE WHEN ?-a.submitted_at>86400000 THEN 300000 WHEN ?-a.submitted_at>3600000 THEN 60000 ELSE 3000 END ORDER BY a.last_poll ASC LIMIT 20",now,now,now);
      let index=0;
      const legacy=Array.from({length:Math.min(4,pending.length)},async()=>{while(index<pending.length)await this.pollRecord(pending[index++]);});
      await Promise.all([this.links?.reconcile(),...legacy]);
    })();
    try {await this.reconciling;} finally {this.reconciling=null;}
  }
  unsubmittedSummary(c) {
    if(c.credit_status==='confirmed' && c.source_provider) {
      return {provider:c.source_provider,state:c.source_provider==='wudi'?'succeeded':'completed',code:maskedCard(this.vault.decrypt(c.code_enc)),
        submitted:true,can_resubmit:false,can_retry:false,confirmation:null,message:'原订单已确认充值完成。'};
    }
    const state=c.status==='ready'?(this.routing.mixed ? (c.source_provider && c.upstream_card_status==='unused'?'unused':'unverified') : 'unused') : this.routing.mixed && c.status==='completed'?'used':c.status;
    return orderWithCardUse(c,{...(this.routing.mixed?{provider:c.source_provider||null}:{}),state:knownUsed(c)?'used':state,code:maskedCard(this.vault.decrypt(c.code_enc)),submitted:false});
  }
  results(values,device) {
    if(!Array.isArray(values)||!values.length||values.length>100)throw new Problem('RESULT_LIMIT','每批查询 1–100 条兑换记录。');
    return values.map(code=>{
      const c=this.card(code),a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
      this.assertUsable(c);
      const link=c.source_provider==='wudi'?this.store.latestPartnerRedemption(c.id):null;
      if(link && !this.links && !a?.submitted_at && ['succeeded','failed','cancelled'].includes(link.state)) {
        return {provider:'wudi',state:link.state,code:maskedCard(this.vault.decrypt(c.code_enc)),confirmation:null,can_retry:false};
      }
      if(c.provider_basis==='conflict' && !a?.submitted_at)return this.unsubmittedSummary(c);
      if(link && this.links && !a?.submitted_at && c.source_provider==='wudi')return this.links.view(link);
      const owned=a?.device_hash===this.vault.hash('device',device);
      if(!a || (!owned && !a.submitted_at))return this.unsubmittedSummary(c);
      return this.view(a,owned);
    });
  }
  async pendingOrderView(card,order) {
    const unresolved=['link_pending','awaiting_customer','retryable_no_task','uncertain','expired','card_unavailable'];
    if(this.routing.mixed && !knownUsed(card) && unresolved.includes(order.state)) {
      try {
        const snapshot=await this.management.readSource(card);
        if(snapshot.used===true)this.store.recordCardUse(card);
      } catch { /* Keep the original order visible if the card-status query is also unavailable. */ }
    }
    return orderWithCardUse(this.management.card(card.id),order);
  }
  async wudiCardSummary(card,orderError) {
    let current=this.management.card(card.id);
    if(knownUsed(current))return this.unsubmittedSummary(current);
    // An unavailable order is not proof of use. Only check the same station's
    // existing card status endpoint for missing orders or an incompatible lookup body.
    if(orderError && !['INTENT_NOT_FOUND','INVALID_REQUEST'].includes(orderError.code))throw orderError;
    if(this.routing.mixed && this.links?.partner.cardStatus && ['ready','processing'].includes(current.status)) {
      this.routing.require(current,'wudi');
      const snapshot=await this.links.partner.cardStatus(this.vault.decrypt(current.source_enc));
      if(snapshot.used===true)current=this.store.recordCardUse(current);
      if(knownUsed(current))return this.unsubmittedSummary(current);
      if(!orderError || orderError.code==='INTENT_NOT_FOUND')return {...this.unsubmittedSummary(current),state:snapshot.status};
    }
    if(orderError && orderError.code!=='INTENT_NOT_FOUND')throw orderError;
    return this.unsubmittedSummary(current);
  }
  async recover(value,device) {
    let c=this.card(value);
    const a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
    this.assertUsable(c);
    if(!c.source_provider && knownUsed(c))return this.unsubmittedSummary(c);
    let provider;
    try {provider=this.routing.require(c);}
    catch(error) {
      if(error.code==='PROVIDER_UNAVAILABLE' && knownUsed(c))return this.results([value],device)[0];
      throw error;
    }
    if(provider==='wudi') {
      let result;
      try {result=await this.links.recover(value);}
      catch(error) {return this.wudiCardSummary(c,error);}
      if(!result)return this.wudiCardSummary(c);
      if(result.state==='succeeded')c=this.store.recordCardUse(c,true);
      return this.pendingOrderView(c,result);
    }
    const owned=a?.device_hash===this.vault.hash('device',device);
    if(!a?.submitted_at) {
      if((!this.routing.mixed && !knownUsed(c)) || !['ready','processing','completed'].includes(c.status))return a && owned ? this.view(a) : this.unsubmittedSummary(c);
      let snapshot;
      try {snapshot=await this.management.readSource(c);}
      catch(error) {
        c=this.management.card(c.id);
        if(!knownUsed(c))throw error;
      }
      if(snapshot?.used===true)c=this.store.recordCardUse(c);
      if(!knownUsed(c) && !['processing','queued','review','uncertain','used'].includes(snapshot?.status)) {
        if(a && owned && snapshot?.status==='unused' && c.status==='ready')return this.view(a);
        return {...this.unsubmittedSummary(c),state:snapshot?.status||'unverified'};
      }
      try {
        const result=await this.partner.call('result-by-code',{code:this.vault.decrypt(c.source_enc)},a?this.device(a):device,{timeout:15000});
        if(this.matchesReceipt(c,result) && (terminal(result.status) || active(result.status))) {
          if(result.status==='completed')c=this.store.recordCardUse(c,true);
          return orderWithCardUse(c,{provider:'legacy',code:maskedCard(this.vault.decrypt(c.code_enc)),state:result.status,submitted:true,email:maskedEmail(email(result.account_email))});
        }
      } catch { /* Preserve confirmed card use when its order cannot be read. */ }
      if(knownUsed(c))return this.unsubmittedSummary(c);
      return {...this.unsubmittedSummary(c),state:'unverified'};
    }
    return this.pendingOrderView(c,this.view(await this.pollRecord(a),owned));
  }
  recent(device) { return [...(this.links?.recent(device)||[]),...this.store.all('SELECT * FROM attempts WHERE device_hash=? ORDER BY created_at DESC LIMIT 30',this.vault.hash('device',device)).map(a=>({...this.view(a),confirmation:null}))].sort((a,b)=>b.created_at-a.created_at).slice(0,30); }
  async orders(input,device) {
    const c=this.card(input.code);
    this.assertUsable(c);
    if(c.source_provider==='wudi' && this.links) {
      let page;
      this.routing.require(c);
      try {page=await this.links.orders(input);}
      catch(error) {
        if(input.before_id)throw error;
        const summary=await this.wudiCardSummary(c,error);
        if(!summary.credit_pending && !summary.submitted)throw error;
        return {orders:[],next_before_id:null,card_status:summary};
      }
      if(!input.before_id && !page.orders.length) {
        try {
          const summary=await this.wudiCardSummary(c);
          if(summary.credit_pending || summary.submitted)return {...page,card_status:summary};
        } catch { /* The order list itself was successfully queried. */ }
      } else if(!input.before_id && page.orders.length) {
        // The first order is the latest. Never use one order's result for a different row.
        const latest=await this.pendingOrderView(c,page.orders[0]);
        return {...page,orders:[latest,...page.orders.slice(1)]};
      }
      return page;
    }
    if(knownUsed(c) && (!c.source_provider || c.source_provider==='wudi' || !this.partner)) {
      return {orders:[],next_before_id:null,card_status:await this.recover(input.code,device)};
    }
    this.routing.require(c,'legacy');
    const rows=this.store.all('SELECT * FROM attempts WHERE card_id=? AND submitted_at IS NOT NULL ORDER BY created_at DESC',c.id);
    if(rows.length) {
      const orders=await Promise.all(rows.map(async row => ({...this.view(await this.pollRecord(row),false),confirmation:null})));
      return {orders,next_before_id:null};
    }
    const result=await this.recover(input.code,device);
    return {orders:result.submitted && !result.credit_pending?[{...result,confirmation:null}]:[],next_before_id:null,...(result.credit_pending?{card_status:result}:{})};
  }
  usedLookupRow(card,summary,orderState) {
    const order=orderState?orderWithCardUse(card,{state:orderState}):this.unsubmittedSummary(card);
    return {...summary,status:order.state,used:true,can_resubmit:false,
      ...(order.credit_pending?{credit_pending:true,message:creditPendingMessage}:{})};
  }
  async wudiLookup(c) {
    const row=this.links.latest(c.id);
    if(row) {
      const current=this.links.view(await this.links.read(row));
      if(current.state==='succeeded')this.store.recordCardUse(c,true);
      return {status:current.state,used:current.state==='succeeded'||current.credit_pending?true:null,message:current.message,query_error:current.query_error};
    }
    if(this.routing.mixed && this.links.partner.cardStatus) {
      const snapshot=await this.links.partner.cardStatus(this.vault.decrypt(c.source_enc));
      if(snapshot.used===true)this.store.recordCardUse(c);
      return {status:snapshot.status,used:snapshot.used};
    }
    return {status:c.status==='completed'?'used':'unverified',used:c.status==='completed'?true:null};
  }
  async lookup(values,device) {
    if(!Array.isArray(values) || !values.length || values.length>100)throw new Problem('LOOKUP_LIMIT','每次查询 1–100 张卡密。');
    const results=[], groups=new Map(), wudi=[];
    for(let i=0;i<values.length;i++) {
      try {
        const c=this.card(values[i]), a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
        if(['disabled','revoked','revoking','invalid'].includes(c.status)) { results[i]={row:i+1,code:normalizeCard(values[i]),status:c.status,used:null,can_resubmit:false}; continue; }
        const summary={row:i+1,code:normalizeCard(values[i]),used:null,can_resubmit:false};
        if(knownUsed(c)) {
          const original=c.source_provider==='wudi'?this.store.latestPartnerRedemption(c.id):a?.submitted_at?a:null;
          results[i]=this.usedLookupRow(c,summary,original?.state);
          continue;
        }
        if(!c.source_provider) {results[i]={...summary,status:'unverified'}; continue;}
        if(c.source_provider==='wudi') {
          wudi.push(async()=>{
            try {
              this.routing.require(c);
              const result=await this.wudiLookup(c);
              const current=this.management.card(c.id);
              results[i]=knownUsed(current)?this.usedLookupRow(current,summary,result.status):{...summary,...result};
            } catch {
              const current=this.management.card(c.id);
              results[i]=knownUsed(current)?this.usedLookupRow(current,summary):{...summary,status:'unavailable'};
            }
          });
          continue;
        }
        const d=a?this.device(a):device;
        if(!groups.has(d))groups.set(d,[]); groups.get(d).push({i,c,a});
      } catch { let code;try{code=normalizeCard(values[i]);}catch{code='格式不正确';}results[i]={row:i+1,code,status:'unknown',used:null,can_resubmit:false}; }
    }
    const wudiWork=Promise.all(Array.from({length:Math.min(3,wudi.length)},async()=>{
      for(let job; (job=wudi.shift());)await job();
    }));
    for(const [d,items] of groups) {
      try {
        const sourceCodes=items.map(({c})=>this.vault.decrypt(c.source_enc));
        const data=await this.partner.call('lookup-batch',{codes:sourceCodes},d);
        if(!Array.isArray(data.results) || data.results.length!==items.length)throw new Error('Invalid batch response');
        if(data.results.some((row,n)=>!row || (row.cdk_code && row.cdk_code!==sourceCodes[n]) ||
            (row.used===true && row.cdk_code!==sourceCodes[n])))throw new Error('Mismatched batch row');
        items.forEach(({i,c,a},n)=>{
          const result=data.results[n];
          const current=result.used===true?this.store.recordCardUse(c):this.management.card(c.id);
          if(knownUsed(current)) {
            results[i]=this.usedLookupRow(current,{row:i+1,code:normalizeCard(values[i])},a?.submitted_at?a.state:null);
            return;
          }
          const localSubmitted=!!a?.submitted_at;
          results[i]={row:i+1,code:normalizeCard(values[i]),status:localSubmitted?a.state:string(result.status,40)||'unknown',used:nullableBoolean(result.used),can_resubmit:!localSubmitted && result.can_resubmit===true,account_email:maskedEmail(email(result.account_email)),plan:string(result.plan,80),used_at:dateValue(result.used_at)};
        });
      } catch {
        for(const {i,c,a} of items) {
          const current=this.management.card(c.id),summary={row:i+1,code:normalizeCard(values[i]),used:null,can_resubmit:false};
          results[i]=knownUsed(current)?this.usedLookupRow(current,summary,a?.submitted_at?a.state:null):{...summary,status:a?.submitted_at?a.state:'unavailable'};
        }
      }
    }
    await wudiWork;
    return results;
  }
  async billing({code,session},device) {
    if(!code && this.links)throw new Problem('BILLING_UNAVAILABLE','请使用本站订阅查询入口。',409);
    if(!!code===!!session)throw new Problem('BILLING_INPUT','请选择卡密或账号凭证中的一种查询方式。');
    let body,d=device;
    if(code) {
      const c=this.card(code),a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
      this.assertUsable(c);
      this.routing.require(c,'legacy');
      if(!a?.submitted_at || a.device_hash!==this.vault.hash('device',device))throw new Problem('BILLING_PROOF_REQUIRED','请在原充值浏览器查询账单，或切换为账号凭证查询。',403);
      body={cdk_code:this.vault.decrypt(c.source_enc)};d=this.device(a);
    }
    else body={token_input:credential(session)};
    const data=await this.partner.call('billing',body,d), summary=data.summary||{};
    const payment=p=>p && typeof p==='object'?{amount:amount(p.amount),currency:string(p.currency,12),date:dateValue(p.date??p.paid_at??p.created_at),status:string(p.status,40),invoice_url:safeURL(p.invoice_url||p.hosted_invoice_url||p.url)}:null;
    return {summary:{email:maskedEmail(email(summary.email)),plan_type:string(summary.plan_type,80),has_active_subscription:nullableBoolean(summary.has_active_subscription)},last_payment:payment(data.last_payment),invoices:Array.isArray(data.invoices)?data.invoices.slice(0,100).map(payment):null,invoice_url:safeURL(data.invoice_url),invoice_data_available:nullableBoolean(data.invoice_data_available)};
  }
  listCards(query='') {
    query=String(query).trim().slice(0,200);
    let rows;
    if(query.toUpperCase().startsWith('PAIPLUS-')) {try{rows=[this.card(query)];}catch{rows=[];}}
    else rows=query?this.store.all('SELECT * FROM cards WHERE instr(reference,?)>0 OR instr(label,?)>0 ORDER BY created_at DESC LIMIT 500',query,query):this.store.all('SELECT * FROM cards ORDER BY created_at DESC LIMIT 500');
    return rows.map(c=>({id:c.id,reference:c.reference,label:c.label,code:maskedCard(this.vault.decrypt(c.code_enc)),status:c.status,created_at:c.created_at}));
  }
  reveal(cardID) { const c=this.store.get('SELECT * FROM cards WHERE id=?',cardID); if(!c)throw new Problem('NOT_FOUND','卡密不存在。',404); if(c.status==='inventory')throw new Problem('CARD_DISABLED','库存卡密待订单交付。',409); this.store.audit('reveal_local_code',c.id); return {code:this.vault.decrypt(c.code_enc)}; }
  disable(cardID,disabled) {
    return this.store.transaction(()=>{
      const c=this.store.get('SELECT * FROM cards WHERE id=?',cardID);
      if(!c)throw new Problem('NOT_FOUND','卡密不存在。',404);
      const a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
      if(this.links?.latest(c.id))throw new Problem('EXTERNAL_LINK_ACTIVE','已创建外部兑换链接，不能在此停用或重置，请联系客服核对。',409);
      if(a?.submitted_at || !['ready','disabled'].includes(c.status))throw new Problem('CARD_IN_USE','已提交或已使用卡密不能在此停用或重新启用，请核对原兑换。',409);
      this.store.run('UPDATE cards SET status=?,updated_at=? WHERE id=?',disabled?'disabled':'ready',Date.now(),c.id); this.store.audit(disabled?'disable':'enable',c.id); return {ok:true};
    });
  }
  releaseCheck(cardID) {
    return this.store.transaction(()=>{
      const c=this.store.get('SELECT * FROM cards WHERE id=?',cardID);
      if(!c)throw new Problem('NOT_FOUND','卡密不存在。',404);
      if(this.links?.latest(c.id))throw new Problem('EXTERNAL_LINK_ACTIVE','外部兑换记录不能解除绑定，请继续查询原记录。',409);
      if(!['ready','disabled'].includes(c.status))throw new Problem('CARD_IN_USE','已销毁、失效或处理中卡密不能解除核验。',409);
      const a=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
      if(!a)return {ok:true};
      if(a.submitted_at || ['preparing','checking'].includes(a.state))throw new Problem('CARD_IN_USE','正在核验或已经提交，不能解除绑定。',409);
      this.update(a,'cancelled',{}, {session_enc:'',preflight_enc:'',confirmation_hash:''});
      this.store.run('UPDATE cards SET attempt_id=NULL,updated_at=? WHERE id=?',Date.now(),c.id);
      this.store.audit('release_unsubmitted_check',c.id);return {ok:true};
    });
  }
}
