import { listedStockCatalog, stockCatalog, checkStock, issueStock, deliverStock, testInventoryCard } from './mapped-stock.mjs';
import { checkoutView, cdkCheckout } from './cdk-checkout.mjs';
import { StockTrials } from './stock-trials.mjs';
import { createServer } from 'node:http';
import { readFile, stat, realpath } from 'node:fs/promises';
import { resolve, extname, sep } from 'node:path';
import { isIP } from 'node:net';
import { Problem, id, equal } from './security.mjs';
import { abuseProtection, clientNetwork } from './abuse.mjs';

const MIME={'.html':'text/html; charset=utf-8','.js':'text/javascript; charset=utf-8','.css':'text/css; charset=utf-8','.png':'image/png','.webp':'image/webp','.svg':'image/svg+xml','.ico':'image/x-icon','.woff2':'font/woff2'};
function cookies(req) { const result={}; for(const entry of String(req.headers.cookie||'').split(';')) { const i=entry.indexOf('='); if(i>0)result[entry.slice(0,i).trim()]=entry.slice(i+1).trim(); } return result; }
async function body(req) {
  if(!String(req.headers['content-type']||'').startsWith('application/json'))throw new Problem('CONTENT_TYPE','请使用 JSON 请求。',415);
  let length=0,parts=[];
  for await(const part of req) { length+=part.length; if(length>262144)throw new Problem('BODY_LIMIT','请求过大，请分批处理。',413); parts.push(part); }
  try { const value=JSON.parse(Buffer.concat(parts).toString('utf8')); if(!value || Array.isArray(value) || typeof value!=='object')throw 0; return value; } catch { throw new Problem('JSON_INVALID','请求格式不正确。'); }
}
export function makeServer({service,config,staticDir,catalogFetch}) {
  if(config.trialStore && config.stockLock)service.trials=new StockTrials(service,config.trialStore,config.stockLock);
  const abuse=abuseProtection(),limit=abuse.hit;
  const root=resolve(staticDir), secure=new URL(config.publicOrigin).protocol==='https:';
  const cookie=(name,value,maxAge)=>`${name}=${value}; Path=/; HttpOnly; SameSite=Strict; Max-Age=${maxAge}${secure?'; Secure':''}`;
  const adminValid=value=>{
    const [expiry,nonce,mac]=String(value||'').split('.');
    return Number(expiry)>Date.now() && Number(expiry)<Date.now()+3601000 && !!nonce && equal(mac,service.vault.hash('admin-session',`${expiry}.${nonce}`));
  };
  return createServer(async(req,res)=>{
    res.setHeader('X-Content-Type-Options','nosniff');res.setHeader('Referrer-Policy','no-referrer');res.setHeader('X-Frame-Options','DENY');
    res.setHeader('X-Robots-Tag','noindex, nofollow, noarchive, nosnippet');
    res.setHeader('Cross-Origin-Resource-Policy','same-origin');res.setHeader('Cross-Origin-Opener-Policy','same-origin');
    res.setHeader('Permissions-Policy','camera=(), microphone=(), geolocation=()');
    res.setHeader('Content-Security-Policy',"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'");
    const send=(status,data)=>{res.writeHead(status,{'Content-Type':'application/json; charset=utf-8','Cache-Control':'private, no-store'});res.end(JSON.stringify(data));};
    let release=()=>{},network=null;
    try {
      const url=new URL(req.url,'http://local'),path=url.pathname;
      if(!path.startsWith('/api/')) {
        if(!['GET','HEAD'].includes(req.method))throw new Problem('METHOD','Method not allowed',405);
        if(path==='/robots.txt'){res.writeHead(200,{'Content-Type':'text/plain; charset=utf-8','Cache-Control':'no-store'});res.end(req.method==='HEAD'?undefined:'User-agent: *\nDisallow: /\n');return;}
        let relative; try { relative=decodeURIComponent(path); } catch { throw new Problem('PATH','Not found',404); }
        if(relative.split('/').some(p=>p.startsWith('.') || p.includes('\\')))throw new Problem('PATH','Not found',404);
        if(!['/','/admin','/index.html','/favicon.ico'].includes(relative) && !/^\/(assets|icons)\/[^/]+$/.test(relative))throw new Problem('PATH','Not found',404);
        if(extname(relative)&&!MIME[extname(relative)])throw new Problem('PATH','Not found',404);
        let file=resolve(root,'.'+relative);
        if(file!==root && !file.startsWith(root+sep))throw new Problem('PATH','Not found',404);
        try { if(!(await stat(file)).isFile())file=resolve(root,'index.html'); } catch { if(extname(path))throw new Problem('PATH','Not found',404); file=resolve(root,'index.html'); }
        const actual=await realpath(file),actualRoot=await realpath(root);
        if(!actual.startsWith(actualRoot+sep))throw new Problem('PATH','Not found',404);
        const data=await readFile(file);res.writeHead(200,{'Content-Type':MIME[extname(file)]||'application/octet-stream','Cache-Control':file.endsWith('index.html')?'private, no-store':'public, max-age=3600'});res.end(req.method==='HEAD'?undefined:data);return;
      }
      res.setHeader('Cache-Control','private, no-store');
      const jar=cookies(req), remote=req.socket.remoteAddress||'unknown';
      const forwarded=req.headers['x-real-ip'];
      const ip=clientNetwork(config.trustProxy && ['127.0.0.1','::1','::ffff:127.0.0.1'].includes(remote) && typeof forwarded==='string' && isIP(forwarded)?forwarded:remote);
      limit(`ip:${ip}`,2000);
      if(url.search)throw new Problem('QUERY_NOT_ALLOWED','请勿将卡密或账号凭证放入网址。',400);
      let device=jar.pai_device;
      if(!/^device-[A-Za-z0-9_-]{32}$/.test(device||'')){device='device-'+id();res.setHeader('Set-Cookie',cookie('pai_device',device,31536000));}
      const deviceKey=service.vault.hash('device',device);
      if(req.method==='GET' && path==='/api/session') {
        send(200,{ok:true,data:{mode:config.mode,provider:service.routing.mixed?'mixed':service.links?'wudi':'legacy',partner_protocol:service.routing.mixed?2:service.links?.partner.protocol||1,brand:'π星卡社',prefix:'PAIPLUS',admin:adminValid(jar.pai_admin),recent:service.recent(device),examples:config.mode==='mock'?config.examples:[]}});return;
      }
      if(req.method!=='POST')throw new Problem('METHOD','Method not allowed',405);
      if(path==='/api/integration/stock-deliver') {
        if(!config.integrationToken || !equal(req.headers.authorization,`Bearer ${config.integrationToken}`))throw new Problem('UNAUTHORIZED','Unauthorized',401);
        send(200,{ok:true,data:deliverStock(service,await body(req))});return;
      }
      if(path==='/api/integration/deliver') {
        if(!equal(req.headers.authorization,`Bearer ${config.integrationToken}`))throw new Problem('UNAUTHORIZED','Unauthorized',401);
        send(200,{ok:true,data:service.deliver(await body(req))});return;
      }
      if(path.startsWith('/api/management/')) {
        if(!config.managementToken || !equal(req.headers.authorization,`Bearer ${config.managementToken}`))throw new Problem('UNAUTHORIZED','Unauthorized',401);
        const input=await body(req),actor=input.actor;
        if(!/^shop-admin:[1-9]\d{0,15}$/.test(actor||''))throw new Problem('ACTOR_REQUIRED','缺少管理员身份。',400);
        const stockOperation = path === '/api/management/stock-check' || path === '/api/management/stock-issue';
        limit(stockOperation ? `management:${actor}:${path}` : `management:${actor}`,120);
        let data;
        if(stockOperation || path==='/api/management/stock-targets') {
          const catalog=config.mode==='live'?await listedStockCatalog(catalogFetch):stockCatalog;
          if(path==='/api/management/stock-targets')data={sku_codes:catalog.map(row=>row.sku_code)};
          else if(path==='/api/management/stock-check')data=await checkStock(service,input,actor,catalog);
          else data=issueStock(service,input,actor,catalog);
        }
        else if(path==='/api/management/cards'){
          if(input.status==='stock_pair' && service.trials)await service.trials.tick();
          data=service.management.list(input);
        }
        else if(path==='/api/management/detail') {
          data=['stock_code','stock_source','stock_verify_on','stock_verify_off','stock_trial_on','stock_trial_off'].includes(input.status)
            ? await service.management.stockPair(input,actor)
            : service.management.detail(input.card_id,actor);
        }
        else if(path==='/api/management/check')data=await service.management.refresh(input.card_id,actor);
        else if(path==='/api/management/manual-status')data=service.management.manual.apply(input,actor);
        else if(path==='/api/management/revoke')data=await service.management.revoke(input,actor);
        else throw new Problem('NOT_FOUND','接口不存在。',404);
        send(200,{ok:true,data});return;
      }
      limit(`public:${ip}`,600);
      if(req.headers.origin!==config.publicOrigin || req.headers['x-pai-request']!=='1')throw new Problem('ORIGIN','请求来源不匹配，请刷新页面。',403);
      const input=await body(req);
      if(path==='/api/demo/examples' && config.mode==='mock' && config.newExamples) {
        limit(`examples:${deviceKey}`,5);config.examples=config.newExamples();send(200,{ok:true,data:{examples:config.examples}});return;
      }
      if(path==='/api/admin/login') {
        limit(`login:${ip}`,5);
        if(!(config.mode==='mock' && input.demo===true) && !equal(input.password,config.adminToken))throw new Problem('LOGIN_FAILED','管理密钥不正确。',401);
        const signed=`${Date.now()+3600000}.${id()}`;
        res.setHeader('Set-Cookie',[cookie('pai_device',device,31536000),cookie('pai_admin',`${signed}.${service.vault.hash('admin-session',signed)}`,3600)]);
        service.store.audit('admin_login','admin');send(200,{ok:true,data:{authenticated:true}});return;
      }
      if(path.startsWith('/api/admin/')) {
        if(!adminValid(jar.pai_admin))throw new Problem('ADMIN_REQUIRED','请先登录管理页。',401);
        let data;
        if(path==='/api/admin/logout'){res.setHeader('Set-Cookie',cookie('pai_admin','',0));data={ok:true};}
        else if(path==='/api/admin/cards')data={cards:service.listCards(input.query),attempts:service.store.all('SELECT * FROM attempts ORDER BY created_at DESC LIMIT 100').map(a=>service.view(a,false))};
        else if(path==='/api/admin/import') {
          limit(`import:${deviceKey}`,5);
          if(service.routing.mixed && Array.isArray(input.rows) && input.rows.some(row=>!['legacy','wudi'].includes(row?.provider)))throw new Problem('IMPORT_INVALID','请为每张导入卡密指定上游兑换站。');
          data={cards:service.issue(input.rows)};
        }
        else if(path==='/api/admin/reveal')data=service.reveal(input.card_id);
        else if(path==='/api/admin/release-check')data=service.releaseCheck(input.card_id);
        else if(path==='/api/admin/disable'){if(typeof input.disabled!=='boolean')throw new Problem('INVALID_ACTION','请选择停用或启用。');data=service.disable(input.card_id,input.disabled);}
        else throw new Problem('NOT_FOUND','接口不存在。',404);
        send(200,{ok:true,data});return;
      }
      limit(`device:${deviceKey}`,400);
      network=ip;
      const action=path.slice(5),weights={'lookup':200,'lookup-batch':200,preview:150,preflight:150,redeem:150,billing:20,'result-by-code':180,results:6000,result:300,'partner-link':150,'partner-retry':20,'partner-check':4,'partner-check-status':35,'partner-confirm':9,'partner-orders':30,'subscription-query':10,'subscription-status':35};
      if(!Object.hasOwn(weights,action))throw new Problem('NOT_FOUND','接口不存在。',404);
      const rows=Array.isArray(input.codes)?Math.max(1,input.codes.length):1;
      const reserveAction = name => {
        if(['preview','lookup','lookup-batch','billing','result-by-code','partner-link','partner-retry'].includes(name))abuse.discovery(ip);
        limit(`action:${ip}:${name==='lookup-batch'?'lookup':name}`,weights[name],['lookup-batch','results'].includes(name)?rows:1);
        if(name==='billing')limit(`billing:${deviceKey}`,10);
      };
      reserveAction(action);
      release=abuse.acquire(ip);
      let data;
      const v2Actions={'partner-check':'check','partner-check-status':'checkStatus','partner-confirm':'confirm','partner-orders':'orders','subscription-query':'querySubscription','subscription-status':'subscriptionStatus'};
      if(service.trials && ['partner-link','partner-check','partner-check-status','partner-confirm','result-by-code'].includes(action)
          && service.trials.blocks(service.card(input.code).id)) {
        data=await service.trials.request(action,input,device);
      }
      else if(action==='partner-orders' && service.routing.mixed){
        data=await service.orders(input,device);
        data.orders=data.orders.map(checkoutView);
      }
      else if(action==='partner-link' && service.routing.mixed) {
        const card=service.card(input.code);
        data=card.status==='inventory' ? await testInventoryCard(service,card,limit) : checkoutView(await service.preview(input.code,device));
      }
      else if(service.routing.mixed && ['partner-check','partner-confirm','partner-check-status'].includes(action) &&
              service.card(input.code).source_provider==='legacy')data=await cdkCheckout(service,action,input,device);
      else if(Object.hasOwn(v2Actions,action)) {
        if(service.links?.partner.protocol!==2)throw new Problem('NOT_FOUND','接口未启用。',404);
        data=await service.links[v2Actions[action]](input,device);
      }
      else if(path==='/api/partner-link'||path==='/api/partner-retry') {
        if(!service.links)throw new Problem('NOT_FOUND','接口未启用。',404);
        if(path==='/api/partner-retry'&&input.confirmed!==true)throw new Problem('CONFIRM_REQUIRED','请确认需要重新生成链接。',409);
        data=await service.links.prepare(input.code,device,{retry:path==='/api/partner-retry'});
      }
      else if(path==='/api/preview') {limit(`preview:${deviceKey}`,120);data=await service.preview(input.code,device);}
      else if(path==='/api/preflight') {
        limit(`preflight:${deviceKey}`,120);
        const legacy=input.include_billing===undefined;
        const reserveBilling=input.include_billing===true||legacy?()=>reserveAction('billing'):undefined;
        const readOnlyOnError=input.include_billing===true && input.subscription_on_error===true;
        data=await service.preflight(input.attempt_id,input.session,device,reserveBilling,legacy,readOnlyOnError);
      }
      else if(path==='/api/redeem') {limit(`redeem:${deviceKey}`,120);data=await service.redeem(input.attempt_id,input.confirmation,input.confirmed,device);}
      else if(path==='/api/result')data=await service.result(input.attempt_id,device);
      else if(path==='/api/results')data={results:service.results(input.codes,device)};
      else if(path==='/api/result-by-code')data=checkoutView(await service.recover(input.code,device));
      else if(path==='/api/lookup-batch'){limit(`lookup:${deviceKey}`,200,Array.isArray(input.codes)?input.codes.length:1);data={results:await service.lookup(input.codes,device)};}
      else if(path==='/api/lookup'){limit(`lookup:${deviceKey}`,200);data=(await service.lookup([input.code],device))[0];}
      else if(path==='/api/billing')data=await service.billing(input,device);
      else throw new Problem('NOT_FOUND','接口不存在。',404);
      if(action==='lookup-batch'||action==='lookup'){const unknown=(action==='lookup-batch'?data.results:[data]).filter(r=>r.status==='unknown').length;if(unknown)abuse.invalid(ip,unknown);}
      send(200,{ok:true,data});
    } catch(error) {
      if(network && ['CARD_NOT_FOUND','INVALID_CODE','ATTEMPT_NOT_FOUND','OTHER_BROWSER','BILLING_PROOF_REQUIRED'].includes(error?.code))try{abuse.invalid(network);}catch(e){error=e;}
      const known=error instanceof Problem;
      if(error?.status===429)res.setHeader('Retry-After','60');
      if(!res.headersSent)send(known?error.status:500,{ok:false,error:{code:known?error.code:'INTERNAL',message:known?error.message:'暂时无法处理，请稍后再试。'}});
      else res.end();
    } finally {release();}
  });
}

