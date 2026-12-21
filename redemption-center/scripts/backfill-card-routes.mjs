import { DatabaseSync } from 'node:sqlite';
import { realpathSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Store } from '../server/store.mjs';
import { vault, Problem } from '../server/security.mjs';
import { CardRouting } from '../server/card-routing.mjs';
import { parseDelivery } from '../server/delivery.mjs';

function verifyRedemptionDatabase(store,crypt) {
  if(store.get("SELECT value FROM meta WHERE key='key_fingerprint'")?.value !== crypt.hash('key','paiplus-key-check')) {
    throw new Error('Master key does not match the redemption database');
  }
  for(const table of ['cards','deliveries','attempts','partner_redemptions']) {
    if(!store.get("SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?",table))throw new Error('Invalid redemption database');
  }
}

export function backfillCardRoutes(store, shop, crypt, {apply=false,prefixes={}}={}) {
  verifyRedemptionDatabase(store,crypt);
  const routing = new CardRouting({store,vault:crypt},{mixed:true,prefixes});
  const purchase = shop.prepare('SELECT upstream_payload FROM procurement_orders WHERE connection_id=? AND local_order_id=?');
  const counts = {deliveries:0,matchedCards:0,alreadyBound:0,reviewDeliveries:0,conflictCards:0};
  for (const delivery of store.all('SELECT reference,fingerprint,card_ids FROM deliveries')) {
    const ref = /^shop:(\d+):order:(\d+)$/.exec(delivery.reference);
    if (!ref) continue;
    counts.deliveries++;
    const payload = purchase.get(ref[1],ref[2])?.upstream_payload;
    if (!payload || crypt.hash('delivery',payload)!==delivery.fingerprint) {counts.reviewDeliveries++;continue;}
    const verify = () => {
      const ids=JSON.parse(delivery.card_ids);
      const rows=parseDelivery(payload,ids.length);
      const pending=[], conflicts=[];
      let known=0, unresolved=false;
      for(const [i,{source,provider}] of rows.entries()) {
        const card=store.get('SELECT * FROM cards WHERE id=? AND reference=?',ids[i],delivery.reference+':'+(i+1));
        if(!card || card.source_hash!==crypt.hash('source',source))throw new Problem('CARD_ROUTE_REVIEW','交付与已发卡不一致。');
        let route;
        try {route=routing.identify(source,provider,'archive');}
        catch(error) {
          if(!(error instanceof Problem) || error.code!=='CARD_ROUTE_REVIEW')throw error;
          conflicts.push(card);
          continue;
        }
        if(!route)unresolved=true;
        else if(routing.conflicts(card,route))conflicts.push(card);
        else if(card.source_provider)known++;
        else pending.push({card,route});
      }
      if(conflicts.length || unresolved) {
        // All receipt rows must match before we place a hold on a known card.
        if(apply)for(const card of conflicts)routing.hold(card);
        return {review:true,conflicts:conflicts.length,matched:0,known:0};
      }
      if(apply)for(const {card,route} of pending)routing.bind(card,route);
      return {review:false,conflicts:0,matched:pending.length,known};
    };
    try {
      const {review,conflicts,matched,known}=apply?store.transaction(verify):verify();
      if(review)counts.reviewDeliveries++;
      counts.conflictCards+=conflicts;
      counts.matchedCards+=matched;
      counts.alreadyBound+=known;
    } catch(error) {
      if(!(error instanceof Problem))throw error;
      counts.reviewDeliveries++;
    }
  }
  return counts;
}

if(process.argv[1] && realpathSync(process.argv[1])===fileURLToPath(import.meta.url)) {
  const [shopFile,redemptionFile,action]=process.argv.slice(2);
  if(!shopFile || !redemptionFile || (action && action!=='--apply') || process.argv.length>5) {
    throw new Error('Usage: node scripts/backfill-card-routes.mjs SHOP_DB REDEMPTION_DB [--apply]');
  }
  const shopPath=realpathSync(shopFile), redemptionPath=realpathSync(redemptionFile);
  if(shopPath===redemptionPath)throw new Error('Expected distinct databases');
  const crypt=vault(process.env.REDEMPTION_MASTER_KEY);
  const shop=new DatabaseSync(shopPath,{readOnly:true});
  const apply=action==='--apply';
  let store;
  try {
    // Validate both files before writable Store construction can run schema migrations.
    shop.prepare('SELECT connection_id,local_order_id,upstream_payload FROM procurement_orders LIMIT 0').all();
    store=new Store(redemptionPath,{readOnly:true});
    verifyRedemptionDatabase(store,crypt);
    const prefixes=JSON.parse(process.env.REDEMPTION_CARD_PREFIXES||'{}');
    if(apply) {
      store.close();store=null;
      store=new Store(redemptionPath);
    }
    const counts=backfillCardRoutes(store,shop,crypt,{apply,prefixes});
    console.log(JSON.stringify({applied:apply,...counts}));
  } finally {store?.close();shop.close();}
}
