import { Problem } from './security.mjs';

const stations = new Map([['cdk.bar','legacy'], ['wudi.cdk.bar','wudi']]);
export const knownProvider = value => value === 'legacy' || value === 'wudi';
const ambiguous = () => new Problem('CARD_ROUTE_REVIEW','卡密的兑换站归属需要核对，请保留原订单联系商家。',409);

export const stationLabel = /(?:上游)?(?:兑换站(?:点)?(?:域名|网址|地址|链接)?|(?:兑换|充值)(?:地址|链接|网址|网站))\s*[：:]\s*/i;
const label = new RegExp('^' + stationLabel.source, 'i');
export function deliveryStation(line) {
  if (!label.test(line) && !/^(?:https?:\/\/|(?:wudi\.)?cdk\.bar(?:\/|$))/i.test(line)) return null;
  const value = line.replace(label,'');
  let url;
  try { url = new URL(value.includes('://') ? value : 'https://' + value); }
  catch { throw ambiguous(); }
  const station = stations.get(url.hostname);
  if (!station || url.protocol !== 'https:' || url.username || url.password || url.port || /[\s\\]/.test(value)) throw ambiguous();
  return station;
}

// A site can label a whole delivery, a blank-line-delimited group, or a run of
// cards before/after the site line. Never borrow a neighbour's ambiguous label.
export function assignStations(blocks) {
  const tokens = blocks.flat();
  const sites = new Set(tokens.filter(t => t.station).map(t => t.station));
  const rows = tokens.filter(t => t.source);
  if (!sites.size) return rows.map(row => ({...row,provider:''}));
  const grouped=blocks.filter(block=>block.length);
  if (grouped.length>1) {
    const standalone=grouped.filter(block=>block.every(token=>token.station));
    if (!standalone.length) return grouped.flatMap(block=>assignStations([block]));
    // A single global heading/footer can label otherwise unlabelled card groups.
    // Never reinterpret an explicit card-and-site block across a blank line.
    const onlySite=standalone.length===1 && standalone[0].length===1 && tokens.filter(token=>token.station).length===1;
    if (!onlySite || (standalone[0]!==grouped[0] && standalone[0]!==grouped.at(-1))) throw ambiguous();
  }
  if (sites.size===1 && tokens.filter(t=>t.station).length===1) {
    if (!tokens[0].station && !tokens.at(-1).station)throw ambiguous();
    return rows.map(row=>({...row,provider:[...sites][0]}));
  }
  // Only accept a complete header or footer grammar. Every run must have a
  // label and every label a non-empty run. Mixed orientations need delimiters.
  const header = !!tokens[0]?.station, sequence = header ? tokens : [...tokens].reverse();
  let station = '', count = 0;
  const result = [];
  for (const token of sequence) {
    if (token.station) {
      if (station && !count) throw ambiguous();
      station = token.station;
      count = 0;
    } else {
      if (!station) throw ambiguous();
      result.push({...token, provider: station});
      count++;
    }
  }
  if (!count) throw ambiguous();
  return header ? result : result.reverse();
}

export function approvedPrefixes(config = {}) {
  if (!config || Array.isArray(config) || typeof config !== 'object') throw new Error('Invalid card prefix configuration');
  const rules = [];
  for (const [provider, prefixes] of Object.entries(config)) {
    if (!knownProvider(provider) || !Array.isArray(prefixes)) throw new Error('Invalid card prefix configuration');
    for (const prefix of prefixes) {
      if (typeof prefix !== 'string' || !/^[A-Z0-9_][A-Z0-9_-]{1,47}-$/i.test(prefix)) throw new Error('Invalid card prefix');
      const value = prefix.toUpperCase();
      if (rules.some(r => r.provider !== provider && (r.value.startsWith(value) || value.startsWith(r.value)))) throw new Error('Overlapping provider prefixes');
      rules.push({value,provider});
    }
  }
  return rules;
}

export class CardRouting {
  constructor(service, {mixed, defaultProvider, prefixes}) {
    this.service = service;
    this.store = service.store;
    this.mixed = mixed;
    this.defaultProvider = defaultProvider;
    this.rules = approvedPrefixes(prefixes);
  }
  identify(source, station, basis = 'delivery') {
    if (station && !knownProvider(station)) throw ambiguous();
    const fromFormat = this.rules.find(r => source.toUpperCase().startsWith(r.value))?.provider;
    if (station && fromFormat && station !== fromFormat) throw ambiguous();
    if (station) return {provider: station, basis};
    if (fromFormat) return {provider: fromFormat, basis: 'format'};
    return null;
  }
  require(card, expected) {
    if (card.provider_basis === 'conflict' || !knownProvider(card.source_provider) || (expected && expected !== card.source_provider)) throw ambiguous();
    if ((card.source_provider === 'wudi' && !this.service.links) ||
        (card.source_provider === 'legacy' && !this.service.partner?.call)) {
      throw new Problem('PROVIDER_UNAVAILABLE','这张卡对应的兑换站暂不可用，请稍后再试。',503);
    }
    return card.source_provider;
  }
  conflicts(card, route) {
    if (card.provider_basis === 'conflict' || (card.source_provider && card.source_provider !== route.provider)) return true;
    const evidence = this.history(card);
    return evidence.conflict || !!(evidence.provider && evidence.provider !== route.provider) ||
      (evidence.pendingWudi && route.provider !== 'wudi');
  }
  hold(card) {
    this.store.run("UPDATE cards SET source_provider='',provider_basis='conflict' WHERE id=?",card.id);
  }
  bind(card, route) {
    if (!route || this.conflicts(card,route)) throw ambiguous();
    if (!card.source_provider) {
      this.store.run("UPDATE cards SET source_provider=?,provider_basis=? WHERE id=? AND source_provider=''",route.provider,route.basis,card.id);
    }
  }
  history(card) {
    const legacy = this.store.get("SELECT 1 AS found FROM attempts WHERE card_id=? AND (submitted_at IS NOT NULL OR (token_enc!='' AND state NOT IN ('cancelled','preview_failed')) OR state IN ('submitting','queued','processing','uncertain','completed')) LIMIT 1",card.id);
    const links = this.store.all('SELECT state,data_enc,exposed_at FROM partner_redemptions WHERE card_id=?',card.id);
    const snapshot=this.store.get('SELECT upstream_snapshot_enc FROM cards WHERE id=?',card.id)?.upstream_snapshot_enc;
    const checked=snapshot ? JSON.parse(this.service.vault.decrypt(snapshot)) : {};
    const confirmedWudi = (checked.scope==='card' && checked.source==='wudi_main') || links.some(row => {
      const data = row.data_enc ? JSON.parse(this.service.vault.decrypt(row.data_enc)) : {};
      return !!(data.id || row.exposed_at || data.submission_pending);
    });
    return {provider: legacy ? 'legacy' : confirmedWudi ? 'wudi' : '',
      conflict: !!legacy && confirmedWudi, pendingWudi: links.some(row => row.state === 'link_pending')};
  }
  restoreHistory() {
    this.store.transaction(() => {
      for (const card of this.store.all("SELECT id,source_enc FROM cards WHERE source_provider='' AND provider_basis!='conflict'")) {
        const history = this.history(card);
        if (history.conflict) { this.hold(card); continue; }
        const format=this.rules.length ? this.identify(this.service.vault.decrypt(card.source_enc),'') : null;
        if (format && history.provider && format.provider!==history.provider) { this.hold(card); continue; }
        const route=history.provider ? {provider:history.provider,basis:'history'} : format;
        if (!route || (history.pendingWudi && route.provider !== 'wudi')) continue;
        this.store.run("UPDATE cards SET source_provider=?,provider_basis=? WHERE id=? AND source_provider=''",route.provider,route.basis,card.id);
      }
    });
  }
}
