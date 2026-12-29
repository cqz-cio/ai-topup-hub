import { Problem } from './security.mjs';

const terminalAttempts=new Set(['completed','declined','failed_precharge','cancelled','failed']);
const terminalLinks=new Set(['succeeded','failed','cancelled','expired','card_unavailable']);
const labels={used:'已使用',unused:'未使用',invalid:'已失效'};
const publicStatus=s=>({ready:'unused',disabled:'unused',completed:'used',failed:'invalid'}[s]||s);
const fail=(code,message)=>new Problem(code,message,409);

export class ManualStatus {
  constructor(manager) {this.manager=manager;this.service=manager.service;this.store=manager.store;this.vault=manager.vault;}
  latest(cardID) {return this.store.get('SELECT * FROM card_manual_reviews WHERE card_id=? ORDER BY sequence DESC LIMIT 1',cardID);}
  view(row,includeReason=false) {
    if(!row)return null;
    return {id:row.id,status:row.target_status,previous_status:publicStatus(row.previous_status),actor:row.actor,created_at:row.created_at,
      ...(includeReason?{reason:this.vault.decrypt(row.reason_enc)}:{})};
  }
  history(cardID) {return this.store.all('SELECT * FROM card_manual_reviews WHERE card_id=? ORDER BY sequence DESC LIMIT 20',cardID).map(row=>this.view(row,true));}
  context(c) {
    const attempt=c.attempt_id?this.store.get('SELECT * FROM attempts WHERE id=?',c.attempt_id):null;
    const link=this.store.latestPartnerRedemption(c.id);
    const linkData=link?.data_enc?JSON.parse(this.vault.decrypt(link.data_enc)):null;
    const last=this.latest(c.id),snapshot=this.manager.snapshot(c);
    const token=this.vault.hash('manual-status',JSON.stringify({status:c.status,updated_at:c.updated_at,checked_at:c.upstream_checked_at,revoked_at:c.revoked_at,
      attempt:attempt?[attempt.id,attempt.state,attempt.revision,attempt.submitted_at]:null,
      link:link?[link.id,link.state,link.updated_at,linkData?.id,!!linkData?.submission_pending]:null,last:last?.id}));
    return {attempt,link,linkData,last,snapshot,token};
  }
  controls(c) {
    const x=this.context(c);let blocked='';
    if(c.revoked_at || ['revoked','revoking'].includes(c.status))blocked='已销毁或销毁核验中的卡密不能手动修改。';
    else if(['preparing','checking'].includes(x.attempt?.state) || (x.attempt?.submitted_at && !terminalAttempts.has(x.attempt.state)))blocked='存在未完成的充值或账号核验，请先确认原任务结果。';
    else if(x.link && (!terminalLinks.has(x.link.state) && !(x.link.state==='link_pending'&&!x.linkData?.id&&!x.linkData?.submission_pending)))blocked='存在未完成的上游兑换记录，请先确认原任务结果。';
    else if(x.link && this.service.links?.jobs?.has(x.link.id))blocked='兑换记录正在同步，请稍后重试。';
    const used=c.status==='completed'||x.snapshot?.used===true||x.last?.target_status==='used';
    const canUnused=!blocked&&!used&&!x.attempt&&!x.link&&
      (c.status==='ready'||(c.status==='invalid'&&x.last?.target_status==='invalid'));
    return {expected_state:x.token,options:[
      {status:'used',label:labels.used,allowed:!blocked,reason:blocked},
      {status:'unused',label:labels.unused,allowed:canUnused,reason:blocked||(!canUnused?'已使用、停用或存在兑换记录的卡密不能直接恢复未使用。':'')},
      {status:'invalid',label:labels.invalid,allowed:!blocked&&!used,reason:blocked||(used?'已使用的卡密保留使用记录，不能改为已失效。':'')},
    ]};
  }
  apply(input,actor) {
    const {card_id:cardID,request_id:requestID,status,expected_state:expected}=input;
    const reason=typeof input.reason==='string'?input.reason.trim():'';
    if(!/^shop-admin:[1-9]\d{0,15}$/.test(actor||''))throw fail('ACTOR_REQUIRED','缺少管理员身份。');
    if(input.confirmed!==true || !reason || reason.length>500 || !Object.hasOwn(labels,status) ||
      !/^[A-Za-z0-9_-]{16,80}$/.test(requestID||'') || typeof expected!=='string' || expected.length<32 || expected.length>128)
      throw fail('MANUAL_CONFIRM_REQUIRED','请选择状态、填写核验说明并明确确认修改。');
    const requestHash=this.vault.hash('manual-request',JSON.stringify({cardID,status,reason,actor}));
    return this.store.transaction(()=>{
      const prior=this.store.get('SELECT * FROM card_manual_reviews WHERE id=?',requestID);
      if(prior) {
        if(prior.request_hash!==requestHash)throw fail('OPERATION_CONFLICT','操作编号已用于其他修改，请重新打开详情。');
        return {card:this.manager.row(this.manager.card(cardID)),review:this.view(prior,true)};
      }
      const c=this.manager.card(cardID),controls=this.controls(c);
      if(controls.expected_state!==expected)throw fail('MANUAL_STATE_CHANGED','卡密状态已变化，请刷新详情后重新核对。');
      const option=controls.options.find(o=>o.status===status);
      if(!option?.allowed)throw fail('MANUAL_STATUS_BLOCKED',option?.reason||'当前卡密不能修改为该状态。');
      const x=this.context(c),now=Date.now(),local={used:'completed',unused:'ready',invalid:'invalid'}[status];
      this.store.run('INSERT INTO card_manual_reviews(id,card_id,sequence,actor,previous_status,target_status,reason_enc,request_hash,created_at) VALUES(?,?,?,?,?,?,?,?,?)',
        requestID,c.id,(x.last?.sequence||0)+1,actor,c.status,status,this.vault.encrypt(reason),requestHash,now);
      this.store.run('UPDATE cards SET status=?,updated_at=? WHERE id=?',local,now,c.id);
      if(x.link?.state==='link_pending'&&!x.linkData?.id&&!x.linkData?.submission_pending) {
        this.store.run("UPDATE partner_redemptions SET state='card_unavailable',data_enc=?,updated_at=?,next_poll=0 WHERE id=?",
          this.vault.encrypt(JSON.stringify({...x.linkData,query_error:null,error_code:'CARD_UNAVAILABLE',message:'商家已人工标记卡密状态，已停止创建新的兑换记录。'})),now,x.link.id);
      }
      this.store.audit('manual_status_'+status,c.id,actor);
      return {card:this.manager.row(this.manager.card(c.id)),review:this.view(this.latest(c.id),true)};
    });
  }
}
