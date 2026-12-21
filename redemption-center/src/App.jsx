import React, { useEffect, useRef, useState } from 'react';
import { ArrowRight, ArrowUpRight, ArrowLeft, Check, CheckCircle2, FileSpreadsheet, Headphones, Info, Layers3, Menu, Moon, Sun, Pause, Play, Search, ShieldCheck, Ticket, UserRound, WalletCards, X, Download, RotateCcw, Copy, LockKeyhole, AlertCircle } from 'lucide-react';
import { SceneMotion } from './SceneMotion.jsx';
import { api, active, terminal, statusLabel, productLabel, extractCard, formatDate } from './api.js';
import { parseRows } from './batch.js';
import { WudiV2Flow } from './WudiV2Flow.jsx';
import { LinkRecharge, LinkBatch, LinkBilling } from './WudiLinkFlow.jsx';
import './wudi-flow.css';
import './design.css';
import './functional.css';
import SessionGuide from './SessionGuide.jsx';
import ConfirmationPanel from './ConfirmationPanel.jsx';

const tools=[{id:'recharge',name:'充值兑换',desc:'验证卡密，核对账号后充值',icon:Ticket},{id:'batch',name:'批量兑换',desc:'导入表格，逐行核对与提交',icon:Layers3},{id:'lookup',name:'卡密查询',desc:'查看使用状态和充值记录',icon:Search},{id:'billing',name:'账单查询',desc:'查看订阅状态及可用账单',icon:WalletCards}];
const wudiTools=[{id:'recharge',name:'兑换套餐',icon:Ticket},{id:'promo',name:'半价兑换',icon:Ticket},{id:'lookup',name:'查询结果',icon:Search},{id:'orders',name:'我的订单',icon:FileSpreadsheet},{id:'billing',name:'订阅查询',icon:WalletCards},{id:'batch',name:'批量兑换',icon:Layers3}];
const steps=['验证卡密','核对账号','确认充值','查看结果'];
function Message({children}){return children?<p role="alert" className="error"><AlertCircle size={16}/>{children}</p>:null;}
function Status({state}){return <span className={'status status-'+state}>{statusLabel(state)}</span>;}
function Money({payment}){return payment?.amount!==null && payment?.amount!==undefined?<>{payment.amount} {payment.currency||''}</>:'暂未提供';}
const sessionHelp={gpt:'粘贴包含 sessionToken 或 session_token 的完整 JSON；只有 Access Token 无法完成充值。',claude:'填写登录账号的 sessionKey，不是 Claude API Key。',grok:'填写该 Grok 账号的 SSO 凭证。',x:'填写包含 billing_email、auth_token、ct0 的 JSON，或邮箱与 cookieHeader。'};

function rechargeStage(attempt) {
  if(!attempt || attempt.state==='preview_failed')return 0;
  if(active(attempt.state)||terminal(attempt.state))return 3;
  return ['checked','blocked'].includes(attempt.state)||attempt.subscription_only?2:1;
}
export function Recharge({config,onChange,initialCode='',initialAttempt=null,onReset,onResult}) {
  const [code,setCode]=useState(initialCode),[session,setSession]=useState(''),[attempt,setAttempt]=useState(initialAttempt),[confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState(''),[stage,setStage]=useState(()=>rechargeStage(initialAttempt));
  const generation=useRef(0), mounted=useRef(true);
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;generation.current++;};},[]);
  const replace=a=>{
    setAttempt(a);setConfirmed(false);
    setStage(rechargeStage(a));
    onResult?.(a);
  };
  async function run(fn,handler) { const version=++generation.current;setBusy(true);setError('');try{const data=await fn();if(mounted.current&&version===generation.current)handler(data);}catch(e){if(mounted.current&&version===generation.current)setError(e.message);}finally{if(mounted.current&&version===generation.current)setBusy(false);} }
  async function verify(e){e.preventDefault();await run(()=>api('preview',{code:extractCard(code)}),replace);onChange();}
  async function check(e){
    e.preventDefault();
    const value=session, withBilling=attempt.product==='gpt';
    setSession('');
    await run(()=>api('preflight',{attempt_id:attempt.attempt_id,session:value,include_billing:withBilling,subscription_on_error:withBilling}),replace);
    onChange();
  }
  async function submit(){await run(()=>api('redeem',{attempt_id:attempt.attempt_id,confirmation:attempt.confirmation,confirmed}),replace);onChange();}
  async function refresh(){if(!attempt)return;await run(()=>api(attempt.recover_by_code?'result-by-code':'result',attempt.recover_by_code?{code:extractCard(code)}:{attempt_id:attempt.attempt_id}),replace);onChange();}
  async function restore(a){await run(()=>api('result',{attempt_id:a.attempt_id}),replace);}
  function reset(){generation.current++;setAttempt(null);setCode('');setSession('');setConfirmed(false);setStage(0);setBusy(false);setError('');onReset?.();onChange();}
  useEffect(()=>{
    if(!attempt || !active(attempt.state))return;
    let cancelled=false,timer;
    const tick=async()=>{try{const a=await api(attempt.recover_by_code?'result-by-code':'result',attempt.recover_by_code?{code:extractCard(code)}:{attempt_id:attempt.attempt_id});if(!cancelled){setAttempt(a);setError('');if(terminal(a.state))onChange();}}catch(e){if(!cancelled)setError(e.message);}if(!cancelled)timer=setTimeout(tick,3500);};
    timer=setTimeout(tick,3500);return()=>{cancelled=true;clearTimeout(timer);};
  },[attempt?.attempt_id,attempt?.state]);
  return <><ol className="stepper">{steps.map((name,i)=><li key={name} className={i===stage?'active':i<stage?'complete':''}><span className="step-number">{i<stage?<Check size={15}/>:i+1}</span><span>{name}</span>{i<3&&<span className="step-line"/>}</li>)}</ol><section className={stage===2?'form-panel glass pf-panel':'form-panel glass'}>
    {stage===0?<form onSubmit={verify}><div className="kicker"><Ticket size={16}/>开始兑换</div><h2>先验证你的卡密</h2><p className="intro">粘贴你的 PAIPLUS 卡密，我们会识别对应商品。</p><label htmlFor="card-code">兑换卡密</label><div className="input-shell"><Ticket size={21}/><input id="card-code" placeholder="请输入或粘贴 PAIPLUS 卡密" autoComplete="off" spellCheck={false} value={code} onChange={e=>setCode(e.target.value)} disabled={busy}/></div><Message>{error}</Message><div className="actions"><button className="primary" disabled={busy}>{busy?'正在验证…':'验证卡密'}<ArrowRight size={18}/></button></div>{config.mode==='mock'&&<div className="demo-picks"><label htmlFor="demo-card">本地联调样例</label><select id="demo-card" value="" disabled={busy} onChange={e=>{const sample=config.examples.find(v=>v.code===e.target.value);if(sample){setCode(sample.code);setSession(sample.session);}}}><option value="">选择一个测试场景</option>{config.examples.map(v=><option key={v.code} value={v.code}>{v.label}</option>)}</select><button type="button" className="text-button" disabled={busy} onClick={()=>run(()=>api('demo/examples',{}),()=>{reset();})}>生成新一组测试卡</button></div>}<div className="quiet-note"><ShieldCheck size={15}/>核对账号并确认后，才会提交充值。</div></form>
    :stage===1?<form onSubmit={check}><div className="kicker"><CheckCircle2 size={16}/>卡密已验证</div><h2>核对要充值的账号</h2><p className="intro">{productLabel(attempt.product,attempt.plan)}{attempt.country?` · ${attempt.country}`:''}</p><SessionGuide product={attempt.product}/><label htmlFor="session-input">账号凭证（Session）</label><textarea id="session-input" value={session} onChange={e=>setSession(e.target.value)} disabled={busy} autoComplete="off" spellCheck={false} placeholder={sessionHelp[attempt.product]||'填写完整账号凭证'}/><p className="field-hint">{sessionHelp[attempt.product]} {attempt.product==='gpt'?'本次核验会查询订阅和可用账单，提交核验后会清空输入框。':'凭证只用于本次核验与充值，提交核验后会清空输入框。'}</p><Message>{attempt.blocking_reason||error}</Message><div className="flow-actions"><button type="button" className="text-button" disabled={busy} onClick={reset}><ArrowLeft size={16}/>更换卡密</button><button className="primary" disabled={busy||!session.trim()}>{busy?'正在核验…':'核验账号'}<UserRound size={17}/></button></div></form>
    :stage===2?<ConfirmationPanel attempt={attempt} confirmed={confirmed} setConfirmed={setConfirmed}
      busy={busy} error={error} onSubmit={submit} onRefresh={refresh}
      onBack={()=>{setStage(1);setConfirmed(false);setError('');setAttempt(a=>({...a,preflight_details:undefined,subscription_only:false,blocking_reason:null}));}}/>
    :<div className="completion"><div className={'result-icon '+(active(attempt.state)?'spinning':'')}>{active(attempt.state)?<RotateCcw size={32}/>:attempt.state==='completed'?<CheckCircle2 size={38}/>:<AlertCircle size={38}/>}</div><div className="kicker">兑换结果</div><h2>{statusLabel(attempt.state)}</h2><p>{attempt.email} · {productLabel(attempt.product,attempt.plan)}</p><p>{attempt.message}</p><Message>{error}</Message><small>刷新页面后，可通过原卡密或下方记录恢复进度。</small><div className="actions"><button className="primary" disabled={busy} onClick={refresh}>刷新状态<RotateCcw size={16}/></button><button className="text-button" disabled={busy} onClick={reset}>兑换另一张</button></div></div>}
  </section>{config.recent.length>0&&<section className="history-panel glass"><h3>本浏览器的兑换记录</h3>{config.recent.slice(0,6).map(a=><button key={a.attempt_id} disabled={busy} onClick={()=>restore(a)}><span><strong>{a.code}</strong><small>{productLabel(a.product,a.plan)} · {formatDate(a.created_at)}</small></span><Status state={a.state}/></button>)}</section>}</>;
}

function Batch({config,onChange}) {
  const [rows,setRows]=useState([]),[busy,setBusy]=useState(false),[error,setError]=useState(''),[confirmed,setConfirmed]=useState(false);
  const stop=useRef(false),alive=useRef(true);useEffect(()=>{alive.current=true;return()=>{stop.current=true;alive.current=false;};},[]);
  async function loadFile(e){const file=e.target.files?.[0];e.target.value='';if(!file)return;setError('');setConfirmed(false);try{if(file.size>2*1024*1024)throw new Error('表格请控制在 2 MB 以内。');const XLSX=await import('xlsx');const book=XLSX.read(await file.arrayBuffer(),{type:'array'}),sheet=book.Sheets[book.SheetNames[0]];if(Object.entries(sheet).some(([k,v])=>!k.startsWith('!')&&v.f))throw new Error('模板中不能包含公式，请粘贴为文本。');const parsed=parseRows(XLSX.utils.sheet_to_json(sheet,{header:1,blankrows:true,defval:'',raw:false}));setRows(parsed);}catch(e){setRows([]);setError(e.message);}}
  async function download(){const XLSX=await import('xlsx');const wb=XLSX.utils.book_new();const data=[['卡密','Session']];if(config.mode==='mock')data.push(...config.examples.filter((_,i)=>[5,6,7].includes(i)).map(v=>[v.code,v.session]));XLSX.utils.book_append_sheet(wb,XLSX.utils.aoa_to_sheet(data),'兑换');XLSX.writeFile(wb,'PAIPLUS批量兑换模板.xlsx');}
  async function run(mode) {
    setBusy(true);setError('');stop.current=false;const next=rows.map(r=>({...r}));
    if(mode==='refresh') {
      try {
        const queried=next.filter(r=>r.attempt?.attempt_id);
        if(queried.length){const data=await api('results',{codes:queried.map(r=>r.code)});queried.forEach((r,i)=>{r.attempt=data.results[i];r.state=r.attempt.state;r.error='';});}
        if(alive.current)setRows(next);
      } catch(e){if(alive.current)setError(e.message);}
      finally{if(alive.current){setBusy(false);setConfirmed(false);onChange();}}
      return;
    }
    for(let i=0;i<next.length;i++) {
      if(stop.current)break;
      const row=next[i];
      if(mode==='submit' && row.attempt?.state!=='checked')continue;
      if(mode==='check' && (row.attempt?.submitted || !row.session))continue;
      try {
        if(mode==='check') {
          row.attempt=await api('preview',{code:row.code});
          if(!row.attempt.submitted){const value=row.session;row.session='';if(alive.current)setRows(next.map(r=>({...r})));row.attempt=await api('preflight',{attempt_id:row.attempt.attempt_id,session:value,include_billing:false});}
          row.session='';
        } else if(mode==='submit') {
          try {row.attempt=await api('redeem',{attempt_id:row.attempt.attempt_id,confirmation:row.attempt.confirmation,confirmed:true});}
          catch {row.attempt={...row.attempt,state:'uncertain',submitted:true};throw new Error('结果待确认，请查询原记录，不要再次提交。');}
        }
        row.state=row.attempt?.state||'pending';row.error='';
      } catch(e){row.session='';row.error=e.message+(mode==='check'?' 如需重新核验，请重新导入该行。':'');row.state=row.attempt?.submitted?'uncertain':'error';}
      if(alive.current)setRows(next.map(r=>({...r})));
    }
    if(alive.current){setBusy(false);setConfirmed(false);onChange();}
  }
  useEffect(()=>{if(busy || !rows.some(r=>active(r.attempt?.state)))return;const timer=setTimeout(()=>run('refresh'),4000);return()=>clearTimeout(timer);},[rows,busy]);
  const eligible=rows.filter(r=>r.attempt?.state==='checked'&&!r.error).length;
  return <section className="form-panel glass"><div className="kicker"><Layers3 size={16}/>多张卡密，一次整理</div><h2>批量兑换</h2><p className="intro">先核验每一行的账号，再确认提交。空行和重复卡密会提示原始行号。</p><label className="upload"><FileSpreadsheet size={32}/><strong>选择 Excel 表格</strong><span>.xlsx / .xls / .csv · 最多 100 行 · 2 MB</span><input type="file" accept=".xlsx,.xls,.csv" disabled={busy} onChange={loadFile}/></label><div className="upload-links"><button className="text-button" onClick={download} disabled={busy}><Download size={15}/>下载模板</button>{config.mode==='mock'&&<button className="text-button" disabled={busy} onClick={()=>{setRows(parseRows([['卡密','Session'],...config.examples.filter((_,i)=>[5,6,7].includes(i)).map(v=>[v.code,v.session])]));setError('');setConfirmed(false);}}>载入联调表格<ArrowRight size={15}/></button>}</div><Message>{error}</Message>{rows.length>0&&<><div className="table-scroll"><table><thead><tr><th>原始行</th><th>卡密 / 账号 / 商品</th><th>状态</th></tr></thead><tbody>{rows.map(r=><tr key={r.row}><td>{r.row}</td><td><strong>{r.code}</strong><small>{r.attempt?.email||'待核验账号'}</small><small>{r.attempt?productLabel(r.attempt.product,r.attempt.plan):''}</small>{r.error&&<small className="row-error">{r.error}</small>}</td><td><Status state={r.state}/></td></tr>)}</tbody></table></div><div className="actions"><button className="primary" disabled={busy||!rows.some(r=>r.session)} onClick={()=>run('check')}>{busy?'正在处理…':'逐行核验账号'}</button><button className="text-button" disabled={busy} onClick={()=>run('refresh')}>刷新本批结果</button>{busy&&<button className="text-button" onClick={()=>{stop.current=true;}}>处理完当前行后暂停</button>}</div>{eligible>0&&<><label className="check-label"><input type="checkbox" checked={confirmed} onChange={e=>setConfirmed(e.target.checked)} disabled={busy}/>我已核对上方 {eligible} 行的账号与套餐，确认逐行充值</label><button className="primary" disabled={busy||!confirmed} onClick={()=>run('submit')}>确认提交 {eligible} 行<ArrowRight size={17}/></button></>}<p className="field-hint">已提交行不会重复发起。离开后，充值进度可在充值页的记录中恢复；未核验的 Session 不会保存到浏览器。</p></>}</section>;
}

function Lookup(){const [text,setText]=useState(''),[result,setResult]=useState([]),[busy,setBusy]=useState(false),[error,setError]=useState('');let alive=useRef(true);useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);async function query(e){e.preventDefault();setBusy(true);setError('');setResult([]);try{const lines=text.trim().split(/\r?\n/);if(lines.some(v=>!v.trim())||lines.length>100)throw new Error('请填写 1–100 张卡密，每行一张，中间不要留空行。');const codes=lines.map(extractCard);const data=await api('lookup-batch',{codes});if(alive.current)setResult(data.results);}catch(e){if(alive.current)setError(e.message);}finally{if(alive.current)setBusy(false);}}return <section className="form-panel glass"><div className="kicker"><Search size={16}/>使用状态，随时可查</div><h2>查询卡密</h2><p className="intro">每行填写一张本站卡密，最多一次查询 100 张。</p><form onSubmit={query}><label htmlFor="lookup-codes">需要查询的卡密</label><textarea id="lookup-codes" placeholder={'PAIPLUS-XXXXXXXXXX-XXXXXXXXXX\n多张卡密请换行'} value={text} onChange={e=>setText(e.target.value)} disabled={busy} spellCheck={false}/><Message>{error}</Message><div className="actions"><button className="primary" disabled={busy}>{busy?'正在查询…':'查询状态'}<Search size={17}/></button></div></form>{result.length>0&&<div className="query-results">{result.map((r,i)=><div className="query-row" key={i}><div><strong>{r.code}</strong><small>{r.account_email||'尚无账号记录'}</small><small>{r.credit_pending?r.message:r.can_resubmit?'源头允许继续核验':'以原兑换记录为准，勿重复提交'}</small></div><Status state={r.status}/></div>)}</div>}</section>;}

function Billing(){const [method,setMethod]=useState('code'),[input,setInput]=useState(''),[result,setResult]=useState(null),[busy,setBusy]=useState(false),[error,setError]=useState('');const alive=useRef(true);useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);async function query(e){e.preventDefault();setBusy(true);setError('');setResult(null);try{const request=method==='code'?{code:extractCard(input)}:{session:input};if(method==='session')setInput('');const data=await api('billing',request);if(alive.current)setResult(data);}catch(e){if(alive.current)setError(e.message);}finally{if(alive.current){setBusy(false);if(method==='session')setInput('');}}}return <section className="form-panel glass"><div className="kicker"><WalletCards size={16}/>了解你的订阅</div><h2>账单与订阅查询</h2><p className="intro">卡密账单需在原充值浏览器查询，也可通过完整 ChatGPT Session 核验。查询邮箱已脱敏。</p><label>查询方式</label><div className="method">{[['code','通过卡密'],['session','通过账号凭证']].map(([id,name])=><button key={id} disabled={busy} className={method===id?'selected':''} onClick={()=>{setMethod(id);setInput('');setResult(null);setError('');}}>{name}</button>)}</div><form onSubmit={query}><label htmlFor="billing-input">{method==='code'?'已绑定账号的 PAIPLUS 卡密':'完整 ChatGPT Session'}</label><textarea id="billing-input" value={input} onChange={e=>setInput(e.target.value)} placeholder={method==='code'?'请输入已使用的 PAIPLUS 卡密':'请粘贴完整 Session JSON'} disabled={busy} autoComplete="off" spellCheck={false}/><Message>{error}</Message><div className="actions"><button className="primary" disabled={busy||!input.trim()}>{busy?'正在查询…':'查询账单'}<ArrowRight size={17}/></button></div></form>{result&&<><div className="account-row"><span className="avatar"><UserRound size={22}/></span><div><strong>{result.summary.email||'邮箱暂未提供'}</strong><small>{result.summary.plan_type||'套餐暂未提供'}</small></div><span className="status">{result.summary.has_active_subscription===true?'订阅中':result.summary.has_active_subscription===false?'无有效订阅':'订阅状态未知'}</span></div><dl className="detail-list"><div><dt>最近付款</dt><dd><Money payment={result.last_payment}/></dd></div><div><dt>付款时间</dt><dd>{formatDate(result.last_payment?.date)}</dd></div><div><dt>账单明细</dt><dd>{result.invoice_data_available===true?'已提供':result.invoice_data_available===false?'暂未提供':'暂不明确'}</dd></div><div><dt>官方发票</dt><dd>{result.invoice_url?<a href={result.invoice_url} target="_blank" rel="noreferrer">查看官方账单 ↗</a>:'暂未提供'}</dd></div></dl>{Array.isArray(result.invoices)&&(result.invoices.length?<div className="query-results">{result.invoices.filter(Boolean).map((p,i)=><div className="query-row" key={i}><div><strong><Money payment={p}/></strong><small>{formatDate(p.date)}</small></div>{p.invoice_url?<a href={p.invoice_url} target="_blank" rel="noreferrer">查看 ↗</a>:<span>无发票链接</span>}</div>)}</div>:<p className="field-hint">已查询到的账单列表为空。</p>)}</>}</section>;}

function Admin({config,onChange}) {
  const [provider,setProvider]=useState('');
  const [query,setQuery]=useState(''),[password,setPassword]=useState(''),[source,setSource]=useState(''),[reference,setReference]=useState(()=>`import-${crypto.randomUUID()}`),[label,setLabel]=useState(''),[cards,setCards]=useState([]),[attempts,setAttempts]=useState([]),[issued,setIssued]=useState([]),[revealed,setRevealed]=useState({}),[busy,setBusy]=useState(false),[error,setError]=useState('');
  const refresh=async()=>{const data=await api('admin/cards',{query});setCards(data.cards);setAttempts(data.attempts);};
  useEffect(()=>{if(config.admin)refresh().catch(e=>setError(e.message));},[config.admin]);
  async function run(fn){setBusy(true);setError('');try{await fn();}catch(e){setError(e.message);}finally{setBusy(false);}}
  async function login(e,demo=false){e?.preventDefault();await run(async()=>{await api('admin/login',demo?{demo:true}:{password});setPassword('');onChange();});}
  async function issue(e){e.preventDefault();await run(async()=>{const lines=source.trim().split(/\r?\n/);if(!lines.length||lines.length>100||lines.some(v=>!v.trim()))throw new Error('每行一张源头卡密，1–100 张，中间不要留空行。');const result=await api('admin/import',{rows:lines.map((s,i)=>({reference:`${reference}:${i+1}`,source_code:s.trim(),label,...(provider?{provider}:{})}))});setIssued(result.cards);setSource('');setProvider('');setReference(`import-${crypto.randomUUID()}`);await refresh();});}
  function download(){const blob=new Blob([issued.map(c=>`来源：${c.reference}\n卡密：${c.code}\n兑换地址：${location.origin}/`).join('\n\n')],{type:'text/plain;charset=utf-8'});const url=URL.createObjectURL(blob),a=document.createElement('a');a.href=url;a.download='PAIPLUS交付卡密.txt';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);}
  return <section className="form-panel glass admin-panel"><div className="kicker"><LockKeyhole size={16}/>站点管理</div><h2>卡密与兑换管理</h2><Message>{error}</Message>{!config.admin?<form onSubmit={login}><p className="intro">使用服务器配置的管理密钥登录。</p><label htmlFor="admin-password">管理密钥</label><input id="admin-password" type="password" autoComplete="off" className="plain-input" value={password} onChange={e=>setPassword(e.target.value)} disabled={busy}/><div className="actions"><button className="primary" disabled={busy||!password}>登录管理页</button>{config.mode==='mock'&&<button type="button" className="text-button" disabled={busy} onClick={()=>login(null,true)}>进入本地联调管理页</button>}</div></form>:<><div className="admin-actions"><button className="text-button" disabled={busy} onClick={()=>run(refresh)}>刷新数据</button><button className="text-button" disabled={busy} onClick={()=>run(async()=>{await api('admin/logout',{});setIssued([]);setRevealed({});setCards([]);setAttempts([]);onChange();})}>退出管理</button></div><form onSubmit={issue}><label htmlFor="import-label">商品备注</label><input id="import-label" className="plain-input" value={label} onChange={e=>setLabel(e.target.value)} placeholder="例如：ChatGPT Plus 1 个月" disabled={busy}/><label htmlFor="import-reference">本批来源编号</label><input id="import-reference" className="plain-input" value={reference} onChange={e=>setReference(e.target.value)} disabled={busy}/>{config.provider==='mixed'&&<><label htmlFor="import-provider">本批卡密的兑换站</label><select id="import-provider" value={provider} onChange={e=>setProvider(e.target.value)} required disabled={busy}><option value="" disabled>请选择卡密来源域名</option><option value="legacy">cdk.bar</option><option value="wudi">wudi.cdk.bar</option></select></>}<label htmlFor="source-codes">源头卡密（每行一张）</label><textarea id="source-codes" value={source} onChange={e=>setSource(e.target.value)} autoComplete="off" spellCheck={false} disabled={busy} placeholder="仅填源头充值卡密，账号组合内容由商城交付接口处理"/><p className="field-hint">生成独立随机的 PAIPLUS 卡密。重复来源编号重放会返回原码；同一源头卡密不能重复发码。</p><button className="primary" disabled={busy||!source.trim()||!reference.trim()}>{busy?'处理中…':'导入并生成本站卡密'}</button></form>{issued.length>0&&<div className="issued"><h3>本批生成 {issued.length} 张</h3>{issued.map(c=><p key={c.id}><code>{c.code}</code></p>)}<button className="text-button" onClick={download}><Download size={16}/>下载交付内容</button></div>}<h3 className="section-label">卡密管理</h3><form onSubmit={e=>{e.preventDefault();run(refresh);}}><label htmlFor="admin-search">查询本站卡密、来源编号或备注</label><input id="admin-search" className="plain-input" value={query} onChange={e=>setQuery(e.target.value)} disabled={busy}/><button className="text-button" disabled={busy}>查询卡密</button></form><p className="field-hint">显示最近 500 条匹配记录，可输入完整本站码查询更早的卡密。</p><div className="table-scroll"><table><thead><tr><th>本站卡密 / 来源</th><th>状态</th><th>操作</th></tr></thead><tbody>{cards.map(c=><tr key={c.id}><td><strong>{revealed[c.id]||c.code}</strong><small>{c.label||c.reference}</small></td><td><Status state={c.status}/></td><td><button className="text-button" disabled={busy} onClick={()=>run(async()=>{if(revealed[c.id]){setRevealed(v=>{const n={...v};delete n[c.id];return n;});return;}const v=await api('admin/reveal',{card_id:c.id});setRevealed(p=>({...p,[c.id]:v.code}));})}>{revealed[c.id]?'隐藏':'查看本站码'}</button>{['ready','disabled'].includes(c.status)&&<button className="text-button" disabled={busy} onClick={()=>run(async()=>{await api('admin/disable',{card_id:c.id,disabled:c.status!=='disabled'});await refresh();})}>{c.status==='disabled'?'启用':'停用'}</button>}{['ready','disabled'].includes(c.status)&&<button className="text-button" disabled={busy} onClick={()=>run(async()=>{await api('admin/release-check',{card_id:c.id});await refresh();})}>解除未提交核验</button>}</td></tr>)}</tbody></table></div><h3 className="section-label">最近兑换</h3>{attempts.slice(0,30).map(a=><div className="query-row" key={a.attempt_id}><div><strong>{a.code}</strong><small>{a.email||'尚未核验账号'} · {formatDate(a.created_at)}</small></div><Status state={a.state}/></div>)}</>}</section>;
}

export function App() {
  const [config, setConfig] = useState(null);
  const [bootError, setBootError] = useState('');
  const [tool, setTool] = useState(location.pathname === '/admin' ? 'admin' : 'recharge');
  const [dark, setDark] = useState(false);
  const [dialog, setDialog] = useState('');
  const [menu, setMenu] = useState(false);
  const [motionEnabled, setMotionEnabled] = useState(() => !window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  const [motionStatus, setMotionStatus] = useState('loading');
  const bootVersion = useRef(0);

  async function boot() {
    const version = ++bootVersion.current;
    try {
      const data = await api('session');
      if (version === bootVersion.current) { setConfig(data); setBootError(''); }
    } catch (error) {
      if (version === bootVersion.current) setBootError(error.message);
    }
  }

  useEffect(() => {
    boot();
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => setMotionEnabled(!preference.matches);
    preference.addEventListener('change', update);
    return () => preference.removeEventListener('change', update);
  }, []);

  const select = id => { setTool(id); setMenu(false); };
  const currentTools = config?.partner_protocol === 2 ? wudiTools : tools;

  function renderFlow() {
    if (config.partner_protocol === 2) return <WudiV2Flow tool={tool} config={config} onChange={boot} LegacyRedeem={Recharge}/>;
    if (tool === 'recharge') return config.provider === 'wudi' ? <LinkRecharge config={config} onChange={boot}/> : <Recharge config={config} onChange={boot}/>;
    if (tool === 'batch') return config.provider === 'wudi' ? <LinkBatch config={config} onChange={boot}/> : <Batch config={config} onChange={boot}/>;
    if (tool === 'lookup') return <Lookup/>;
    return config.provider === 'wudi' ? <LinkBilling/> : <Billing/>;
  }

  const helpText = config?.partner_protocol === 2
    ? '先验证卡密，再粘贴完整 Session 预检。核对账号、套餐和订阅详情，由你确认后才提交兑换。处理中请继续查询原订单。'
    : config?.provider === 'wudi'
      ? '获取链接后，在兑换站核对账号与套餐并确认。回到这里可查看结果；处理中请继续查询原记录。'
      : tool === 'batch'
        ? '请核对每一行的邮箱和商品。结果待确认的行只会查询原记录。'
        : tool === 'billing'
          ? '账单和发票以实际查询结果为准，缺失信息会显示为暂未提供。'
          : '卡密决定充值商品和套餐。请在下一步核对账号，确认后再提交。';

  return <div className={'app layout-sidebar' + (dark ? ' dark' : '')}>
    <div className="scene" aria-hidden="true">{motionEnabled && <SceneMotion onStatus={setMotionStatus}/>}</div>
    <div className="wash" aria-hidden="true"/>
    <header className="site-header">
      <div className="header-inner">
        <a className="brand" href="/">
          <span className="logo"><img src="/assets/brand-logo.png" alt="派大星"/></span>
          <span><b>π星卡社</b><small>卡密兑换 · 自助服务</small></span>
        </a>
        <nav className={'site-nav ' + (menu ? 'open' : '')} aria-label="主导航">
          <button className="active" onClick={() => select('recharge')}><Ticket size={16}/>兑换中心</button>
          <button onClick={() => { setMenu(false); setDialog('guide'); }}><Info size={16}/>帮助</button>
        </nav>
        <div className="header-right">
          <button className="icon-button" aria-label={dark ? '切换浅色模式' : '切换深色模式'} onClick={() => setDark(!dark)}>{dark ? <Sun size={19}/> : <Moon size={19}/>}</button>
          <button className="mobile-menu icon-button" aria-label={menu ? '收起导航' : '展开导航'} aria-expanded={menu} onClick={() => setMenu(!menu)}><Menu size={20}/></button>
        </div>
      </div>
    </header>
    <main className="page">
      <div className="page-heading">
        <div><div className="eyebrow">π星卡社 / 自助服务</div><h1>{tool === 'admin' ? '站点管理' : '兑换中心'}</h1><p>从一张卡密开始，轻松完成充值。</p></div>
        <button className="preview-badge motion-toggle" aria-label={motionEnabled ? '暂停背景动画' : '开启背景动画'} aria-pressed={motionEnabled && motionStatus === 'playing'} disabled={motionStatus === 'unavailable'} onClick={() => setMotionEnabled(!motionEnabled)}>
          {motionEnabled && motionStatus !== 'unavailable' ? <Pause size={14}/> : <Play size={14}/>}
          <span>{motionStatus === 'unavailable' ? '静态背景' : !motionEnabled ? '动态已暂停' : motionStatus === 'playing' ? '动态已开启' : '背景加载中'}</span>
        </button>
      </div>
      {config?.mode === 'mock' && <div className="environment-note"><Info size={16}/><span>本地联调：卡密由本机数据库生成，充值走模拟源头，不产生真实充值。请使用测试账号凭证。</span></div>}
      {!config ? <section className="form-panel glass">
        <h2>{bootError ? '服务暂未连接' : '正在连接兑换服务…'}</h2><Message>{bootError}</Message>
        {bootError && <button className="primary" onClick={boot}>重新连接</button>}
      </section> : <div className={'workspace ' + (tool === 'admin' ? 'admin-workspace' : '')}>
        <nav className="tool-nav" aria-label="兑换工具" role="tablist">
          <p className="sidebar-caption">自助服务</p>
          {currentTools.map(({ id, name, icon: Icon }) => <button role="tab" aria-selected={tool === id} className={'tool-tab ' + (tool === id ? 'selected' : '')} key={id} onClick={() => select(id)}><Icon size={19}/><span>{name}</span></button>)}
          <button className="sidebar-help" onClick={() => setDialog('support')}><Headphones size={18}/>需要帮助？</button>
        </nav>
        <div className="tool-content" role="tabpanel" aria-label={currentTools.find(item => item.id === tool)?.name || '站点管理'}>
          {tool === 'admin' ? <Admin config={config} onChange={boot}/> : <div className="functional-work-grid">
            <div className="main-flow" key={tool}>{renderFlow()}</div>
            <aside className="help-area">
              <ShieldCheck size={25}/>
              <h3>{tool === 'batch' ? '每一行，都准确配对' : tool === 'billing' ? '订阅信息，一目了然' : '兑换前的小提醒'}</h3>
              <p>{helpText}</p>
              <div className="help-links"><button onClick={() => setDialog('guide')}><Info size={17}/>查看兑换说明<ArrowUpRight size={15}/></button></div>
              <div className="help-bottom">遇到问题？<button onClick={() => setDialog('support')}>联系客服</button></div>
            </aside>
          </div>}
        </div>
      </div>}
      <footer className="page-footer">
        <span><ShieldCheck size={15}/>先核对，再提交，每一步都清楚。</span>
        <div className="footer-links"><button className="text-button" onClick={() => setDialog('support')}><Headphones size={16}/>联系客服</button><a href="/admin" className="text-button">站点管理</a></div>
      </footer>
    </main>
    {dialog && <div className="modal-backdrop" onClick={() => setDialog('')}>
      <section className={'modal glass' + (dialog === 'guide' && config?.partner_protocol === 2 ? ' session-guide-modal' : '')} role="dialog" aria-modal="true" aria-labelledby="dialog-title" onClick={event => event.stopPropagation()}>
        <button className="close icon-button" aria-label="关闭" onClick={() => setDialog('')}><X size={21}/></button>
        <h2 id="dialog-title">{dialog === 'support' ? '联系客服' : '兑换使用说明'}</h2>
        {dialog === 'support' ? <>
          <p>请联系向你提供卡密的客服，并提供兑换时间、问题截图或本站兑换记录，以便核对处理。</p>
          <p>不要在公开聊天中发送账号凭证或完整卡密。</p>
        </> : config?.partner_protocol === 2 ? <>
          <p>1. 使用订单中的 PAIPLUS 卡密验证套餐和地区。</p>
          <p>2. 粘贴完整 Session，阅读并同意预检说明。已有相同网页订阅时，服务方可能关闭自动续费。</p>
          <p>3. 预检通过后核对账号及订阅详情，在两分钟授权期限内勾选确认并提交兑换。</p>
          <p>4. 排队、处理中或结果待核实时，继续查询原订单。只有明确成功才视为完成。</p>
          <p>查询结果和我的订单可用原本站卡密找回；订阅查询无需卡密，不提交充值。批量卡密须逐张核对并确认。</p>
          <SessionGuide product="gpt" preflight standalone />
        </> : config?.provider === 'wudi' ? <>
          <p>1. 输入你收到的 PAIPLUS 卡密，获取专属兑换链接。</p>
          <p>2. 复制页面私下显示的兑换卡密，打开专属链接，在兑换站粘贴。</p>
          <p>3. 在兑换站核对账号与套餐，并由你确认充值。创建链接不会充值。</p>
          <p>4. 返回本站查看结果。处理中或待核实时继续查询原记录，不能重复提交。</p>
          <p>新协议无需在本站填写 Session；批量表格只填写一列卡密。当前服务未提供账单及未使用卡密核验。</p>
        </> : <>
          <p>1. 输入你收到的 PAIPLUS 卡密，核对商品与套餐。</p>
          <p>2. 按对应产品提示填写账号凭证，核验邮箱。</p>
          <p>3. 确认账号无误后提交充值。</p>
          <p>4. 等待状态变为“已完成”。处理中或结果待确认时查询原记录，勿重复兑换。</p>
          <p>批量表格在本地读取，每行的卡密与 Session 始终按原行号配对。</p>
        </>}
      </section>
    </div>}
  </div>;
}
