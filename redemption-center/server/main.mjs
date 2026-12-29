import { resolve } from 'node:path';
import { realpathSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Store } from './store.mjs';
import { vault, id } from './security.mjs';
import { Partner } from './partner.mjs';
import { MockPartner } from './mock.mjs';
import { RedemptionService } from './service.mjs';
import { makeServer } from './http.mjs';
import { WudiV2 } from './wudi-v2.mjs';
import { MockWudiV2 } from './mock-wudi-v2.mjs';
import { broker } from './trial-lock.mjs';

export function start(env=process.env) {
  const mode=env.REDEMPTION_MODE;
  if(!['mock','live'].includes(mode))throw new Error('Set REDEMPTION_MODE explicitly to mock or live');
  const host=env.REDEMPTION_HOST||'127.0.0.1',port=Number(env.REDEMPTION_PORT||8190);
  if(mode==='mock' && !['127.0.0.1','::1'].includes(host))throw new Error('Mock mode must bind loopback');
  const publicOrigin=new URL(env.REDEMPTION_PUBLIC_ORIGIN||'http://127.0.0.1:5190').origin;
  if(mode==='live' && !publicOrigin.startsWith('https://'))throw new Error('Live mode requires an HTTPS public origin');
  if(mode==='mock' && !['127.0.0.1','localhost','[::1]'].includes(new URL(publicOrigin).hostname))throw new Error('Mock public origin must be loopback');
  for(const key of ['REDEMPTION_ADMIN_TOKEN','REDEMPTION_INTEGRATION_TOKEN'])if((env[key]||'').length<32)throw new Error(`${key} must have at least 32 characters`);
  if(env.REDEMPTION_ADMIN_TOKEN===env.REDEMPTION_INTEGRATION_TOKEN)throw new Error('Use separate admin and integration credentials');
  if(env.REDEMPTION_MANAGEMENT_TOKEN && (env.REDEMPTION_MANAGEMENT_TOKEN.length<32 || [env.REDEMPTION_ADMIN_TOKEN,env.REDEMPTION_INTEGRATION_TOKEN].includes(env.REDEMPTION_MANAGEMENT_TOKEN)))throw new Error('Use a separate management credential with at least 32 characters');
  const provider=env.REDEMPTION_PROVIDER||(mode==='mock'?'mixed':'legacy');
  if(!['legacy','wudi','mixed'].includes(provider))throw new Error('Invalid REDEMPTION_PROVIDER');
  const mixed=provider==='mixed';
  if(mode==='live' && provider!=='wudi' && !env.CDK_PARTNER_PASSWORD?.trim())throw new Error('CDK_PARTNER_PASSWORD is required for cdk.bar');
  if(mode==='live' && provider!=='legacy' && !env.WUDI_PARTNER_KEY?.trim())throw new Error('WUDI_PARTNER_KEY is required for Wudi');
  const store=new Store(env.REDEMPTION_DB||resolve('runtime/redemption.db'));
  const partner=mode==='mock'?new MockPartner(store):env.CDK_PARTNER_PASSWORD?new Partner({password:env.CDK_PARTNER_PASSWORD}):null;
  const linkPartner=provider!=='legacy'?(mode==='mock'?new MockWudiV2(store):new WudiV2({key:env.WUDI_PARTNER_KEY})):null;
  const prefixes=JSON.parse(env.REDEMPTION_CARD_PREFIXES||'{}');
  const service=new RedemptionService({store,vault:vault(env.REDEMPTION_MASTER_KEY),partner,linkPartner,publicOrigin,mock:mode==='mock',mixed,prefixes});
  const config={mode,publicOrigin,trustProxy:env.REDEMPTION_TRUST_PROXY==='loopback',adminToken:env.REDEMPTION_ADMIN_TOKEN,integrationToken:env.REDEMPTION_INTEGRATION_TOKEN,managementToken:env.REDEMPTION_MANAGEMENT_TOKEN,examples:[]};
  const examples=group=>{
    const result=[];
    for(const [i,scenario,product,label] of [[1,'success','gpt','GPT 正常充值'],[2,'success','grok','Grok 无预检票据'],[3,'blocked','gpt','原订阅阻断'],[4,'uncertain','gpt','提交超时后恢复'],[5,'failed','gpt','终态失败'],[6,'success','claude','Claude 充值'],[7,'success','x','X 充值'],[8,'success','gpt','批量备用']]) {
      const source=group?`MOCKCARD-${group}-${i}`:`MOCKCARD-${String(i).padStart(10,'0')}-ABCDEFGHIJ`;
      partner.seed(source,scenario,product);
      const station=provider==='wudi' || (mixed && i%2===0)?'wudi':'legacy';
      const card=service.issue([{reference:group?`mock:${group}:${i}`:`mock:${i}`,source_code:source,provider:station,label}])[0];
      result.push({code:card.code,label,session:JSON.stringify({demo:true,email:`demo${i}@example.com`})});
    }
    return result;
  };
  if(mode==='mock') {
    const saved=store.get("SELECT value FROM meta WHERE key='mock_group'")?.value;
    config.examples=examples(mixed?'dual-'+(saved||'initial'):provider==='wudi'?'wudi-'+(saved||'initial'):saved);
    config.newExamples=()=>{const group=id();const cards=examples(mixed?'dual-'+group:group);store.run("INSERT OR REPLACE INTO meta(key,value) VALUES('mock_group',?)",group);return cards;};
  }
  if(env.REDEMPTION_STOCK_LOCK){
    if(mode!=='live' || !mixed || !env.REDEMPTION_DB || !env.REDEMPTION_MANAGEMENT_TOKEN ||
       !env.REDEMPTION_STOCK_LOCK.startsWith('/') || !env.REDEMPTION_STOCK_LOCK.endsWith('.sock') ||
       resolve(env.REDEMPTION_STOCK_LOCK)!==env.REDEMPTION_STOCK_LOCK ||
       env.REDEMPTION_STOCK_LOCK!==env.REDEMPTION_STOCK_LOCK_ALLOWED)throw new Error('Invalid inventory checkout configuration');
    config.trialStore=new Store(env.REDEMPTION_DB+'.stock-trials');
    config.stockLock=broker(env.REDEMPTION_STOCK_LOCK);
  }
  const server=makeServer({service,config,staticDir:env.REDEMPTION_STATIC_DIR||resolve('dist/client')});
  let syncTrials=null, syncing=null;
  if(service.trials) {
    const sync=()=>{
      if(!syncing)syncing=service.trials.reconcile().catch(()=>console.warn('Stock trial reconciliation pending')).finally(()=>{syncing=null});
    };
    sync();
    syncTrials=setInterval(sync,3000);syncTrials.unref();
  }
  server.requestTimeout=180000;server.headersTimeout=15000;
  const cleanup=setInterval(()=>service.expire(),60000);cleanup.unref();
  const reconcile=setInterval(()=>service.reconcile().catch(()=>{}),3000);reconcile.unref();
  const cardSync=setInterval(()=>service.management.reconcile().catch(()=>{}),30000);cardSync.unref();
  server.listen(port,host,()=>console.log(`PAIPLUS ${mode} API listening on ${host}:${port}`));
  let stopped=false;
  const stop=()=>{if(stopped)return;stopped=true;clearInterval(cleanup);clearInterval(reconcile);clearInterval(cardSync);clearInterval(syncTrials);server.close(async()=>{try{await Promise.allSettled([syncing,service.reconciling,service.links?.reconciling,...(service.links?.jobs.values()||[]),service.management.reconciling,...service.management.jobs.values()]);}finally{config.trialStore?.close();store.close();}});};
  process.once('SIGTERM',stop);process.once('SIGINT',stop);
  return {server,service,config,stop};
}
if(process.argv[1] && realpathSync(process.argv[1])===fileURLToPath(import.meta.url))start();

