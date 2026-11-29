"""Poll the signed, read-only ELLAIX catalog; reconcile catalog data atomically.

Existing retail prices are preserved. Reviewed regional listings update their
region and supplier mapping together. New items are priced at cost * 1.22,
rounded up to cents. No order/payment/procurement API exists here.
Unmapped compatible goods become unpublished drafts, including first discovery.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from datetime import datetime, timezone
from decimal import Decimal, ROUND_CEILING
import hashlib
from html import escape
import json
from pathlib import Path
import re
import sqlite3
import sys
import time
import urllib.parse
import urllib.request

SUPPLIER = 'https://ellaixshop.com'
MERCHANT = '1039'
READ_ENDPOINTS = {'/shared/commodity/items', '/shared/commodity/item',
                  '/shared/commodity/valuation', '/shared/commodity/stock'}


def require(ok, message):
    if not ok:
        raise ValueError(message)


def stamp():
    return datetime.now(timezone.utc).isoformat()


def encoded(value):
    return json.dumps(value, ensure_ascii=False, separators=(',', ':'))


def amount(value):
    number = Decimal(str(value))
    require(number.is_finite() and 0 < number < Decimal('100000000'), 'Invalid supplier cost')
    require(number == number.quantize(Decimal('.01')), 'Unsupported fractional cost')
    return number


def new_price(cost):
    return format((amount(cost) * Decimal('1.22')).quantize(Decimal('.01'), rounding=ROUND_CEILING), '.2f')


def connection(db):
    rows = db.execute('SELECT * FROM site_connections WHERE base_url=? AND api_key=? AND deleted_at IS NULL',
                      (SUPPLIER, MERCHANT)).fetchall()
    require(len(rows) == 1, 'Supplier identity changed')
    c = dict(rows[0])
    require(c['protocol'] == 'acg-faka' and c['status'] == 'active' and not c['auto_sync_price']
            and Decimal(str(c['exchange_rate'])) == 1, 'Supplier configuration changed')
    return c


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class Supplier:
    def __init__(self, conn, config_file):
        # Existing backend encryption, decrypted only in the service process.
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        import yaml
        config = yaml.safe_load(Path(config_file).read_text('utf-8'))
        raw = bytes.fromhex(conn['api_secret'])
        key = hashlib.sha256(config['app']['secret_key'].encode()).digest()
        self.secret = AESGCM(key).decrypt(raw[:12], raw[12:], None).decode()

    def post(self, endpoint, extra=None):
        require(endpoint in READ_ENDPOINTS, 'Read-only supplier endpoint required')
        values = {**(extra or {}), 'app_id': MERCHANT}
        signing = {k: str(v) for k, v in values.items() if v != ''}
        text = urllib.parse.unquote_plus(urllib.parse.urlencode(sorted(signing.items())) + '&key=' + self.secret)
        values['sign'] = hashlib.md5(text.encode()).hexdigest()
        req = urllib.request.Request(SUPPLIER + endpoint, data=urllib.parse.urlencode(values).encode(),
                                     headers={'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json'})
        # No redirects, proxies, cookies, or arbitrary supplier-provided URLs.
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with opener.open(req, timeout=12) as response:
            raw = response.read(8 * 1024 * 1024 + 1)
        require(len(raw) <= 8 * 1024 * 1024, 'Supplier response too large')
        result = json.loads(raw)
        require(result.get('code') == 200, 'Supplier read rejected')
        return result['data']


def catalog(client):
    groups = client.post('/shared/commodity/items')
    require(isinstance(groups, list), 'Invalid catalog')
    result = {}
    for group in groups:
        require(type(group.get('id')) is int and isinstance(group.get('children'), list), 'Invalid category')
        for item in group['children']:
            uid = item.get('id')
            require(type(uid) is int and uid > 0 and uid not in result and isinstance(item.get('code'), str)
                    and item['code'], 'Invalid or duplicate supplier identity')
            result[uid] = {**item, 'category_id': group['id'], 'category_name': str(group.get('name', ''))}
    require(len(result) <= 2000, 'Catalog limit exceeded')
    return result


def inspect_item(client, entry):
    item = client.post('/shared/commodity/item', {'code': entry['code']})
    require(item['id'] == entry['id'] and item['code'] == entry['code'], 'Supplier identity mismatch')
    require(type(item.get('status')) is int and type(item.get('delivery_way')) is int, 'Invalid item state')
    low, high = item.get('minimum', 0), item.get('maximum', 0)
    require(type(low) is int and type(high) is int and 0 <= low <= 100000 and 0 <= high <= 100000
            and (not high or low <= high), 'Invalid quantity limits')
    supported = (item['delivery_way'] == 0 and item.get('config') in (None, '', [], {})
                 and item.get('widget') in (None, '', [], {}) and not item.get('only_user') and low <= 1)
    active = supported and item['status'] == 1
    result = {'id': item['id'], 'code': item['code'], 'title': str(item.get('name', '')),
              'category_id': entry['category_id'], 'category_name': entry['category_name'],
              'description': str(item.get('description', '')), 'minimum': low, 'maximum': high,
              'supported': supported, 'active': active, 'stock': 0, 'cost': None}
    require(0 < len(result['title']) <= 500 and len(result['description']) <= 200000, 'Invalid product text')
    if active:
        q = client.post('/shared/commodity/valuation', {'code': item['code'], 'num': '1', 'race': '', 'card_id': '0'})
        result['cost'] = format(amount(q['price']), '.2f')
        # The supplier settles purchases from its own prepaid balance.  Treat the
        # signed quote as balance units regardless of the informational currency
        # label, while retaining that label in the private source snapshot for
        # diagnostics.  Local retail prices are maintained independently below.
        result['quote_currency'] = str(q.get('currency_code') or '').strip().upper()
        s = client.post('/shared/commodity/stock', {'code': item['code'], 'race': ''})
        require(re.fullmatch(r'\d+', str(s['stock'])) is not None, 'Invalid stock')
        result['stock'] = int(s['stock'])
        require(result['stock'] <= 2147483647, 'Stock out of range')
    return result


def fetch(client):
    started = stamp()
    entries = catalog(client)
    values, failures = {}, []
    def read(entry):
        try:
            return entry['id'], inspect_item(client, entry), None
        except Exception as error:
            return entry['id'], None, type(error).__name__
    with ThreadPoolExecutor(max_workers=2) as pool:
        for uid, value, error in pool.map(read, entries.values()):
            if error:
                failures.append({'source_id': uid, 'error_type': error})
            else:
                values[uid] = value
    # A moving/truncated directory is not evidence that products disappeared.
    ending = catalog(client)
    require({k: v['code'] for k, v in entries.items()} == {k: v['code'] for k, v in ending.items()},
            'Catalog changed during fetch; retry next cycle')
    return {'at': started, 'finished_at': stamp(), 'ids': sorted(entries), 'items': values, 'failures': failures}


def schema(db):
    db.execute('CREATE TABLE IF NOT EXISTS ellaix_catalog_meta (id INTEGER PRIMARY KEY CHECK(id=1), last_at TEXT NOT NULL)')
    db.execute('''CREATE TABLE IF NOT EXISTS ellaix_catalog_items (
        source_id INTEGER PRIMARY KEY, mapping_id INTEGER, product_id INTEGER,
        held INTEGER NOT NULL DEFAULT 0, auto_priced INTEGER NOT NULL DEFAULT 0,
        expected_active INTEGER, expected_updated TEXT, missing_count INTEGER NOT NULL DEFAULT 0,
        source_json TEXT, issue TEXT, first_seen TEXT NOT NULL, last_seen TEXT NOT NULL)''')
    db.execute('''CREATE TABLE IF NOT EXISTS ellaix_catalog_events (
        id INTEGER PRIMARY KEY, at TEXT NOT NULL, source_id INTEGER, kind TEXT NOT NULL, detail TEXT NOT NULL)''')


def insert(db, table, values):
    return db.execute('INSERT INTO ' + table + ' (' + ','.join(values) + ') VALUES (' +
                      ','.join('?' for _ in values) + ')', list(values.values())).lastrowid


def update(db, table, uid, values):
    db.execute('UPDATE ' + table + ' SET ' + ','.join(k + '=?' for k in values) + ' WHERE id=?',
               [*values.values(), uid])


def event(db, at, uid, kind, detail):
    insert(db, 'ellaix_catalog_events', dict(at=at, source_id=uid, kind=kind, detail=encoded(detail)))


def source_fingerprint(source):
    return {k: source[k] for k in ('code', 'title', 'description', 'category_id', 'minimum', 'maximum', 'supported')}


def make_cover(source):
    # Native SVG, no copied opaque supplier image or external links/resources.
    title = re.sub('<[^>]*>', '', source['title'])[:60]
    lines = [escape(title[i:i+20]) for i in range(0, len(title), 20)]
    texts = ''.join(f'<text x="60" y="{230+i*56}" font-size="34">{line}</text>' for i, line in enumerate(lines))
    return (f'<svg xmlns="http://www.w3.org/2000/svg" width="960" height="540" viewBox="0 0 960 540">'
            f'<g fill="#174c42" font-family="sans-serif"><text x="60" y="110" font-size="25">π星卡社 · 自动交付</text>{texts}'
            '<text x="60" y="475" font-size="22">付款后在订单详情领取</text></g>'
            '<g transform="translate(720 270)" fill="none" stroke="#377d70" stroke-width="5">'
            '<rect x="-95" y="-110" width="190" height="220" rx="30" fill="#ffffff" fill-opacity=".12"/>'
            '<path d="M-45 -20L-10 18L52 -48M-45 65H45"/></g></svg>').encode()


def new_product(db, cid, source, at, upload_root, apply, regional=False):
    # Match an existing source category through existing mappings only. Ambiguous
    # categories wait for review rather than inventing/moving local categories.
    candidates = set()
    observed = 'SELECT source_json,product_id FROM ellaix_catalog_items WHERE product_id IS NOT NULL AND source_json IS NOT NULL'
    if regional:
        observed += ' UNION ALL SELECT source_json,product_id FROM ellaix_regional_items WHERE source_json IS NOT NULL'
    for row in db.execute(observed):
        previous = json.loads(row['source_json'])
        if previous.get('category_id') == source['category_id']:
            cat = db.execute('SELECT c.id FROM products p JOIN categories c ON c.id=p.category_id WHERE p.id=? '
                             'AND p.deleted_at IS NULL AND c.deleted_at IS NULL AND c.is_active=1', (row['product_id'],)).fetchone()
            if cat:
                candidates.add(cat[0])
    category_review = len(candidates) != 1
    if category_review:
        cat = db.execute("SELECT id FROM categories WHERE slug='ellaix-pending-review' AND deleted_at IS NULL").fetchone()
        if cat:
            candidates = {cat[0]}
        else:
            candidates = {insert(db, 'categories', dict(parent_id=0, slug='ellaix-pending-review',
                name_json=encoded({'zh-CN': '上游新品待审核'}), icon='', sort_order=999,
                is_active=0, created_at=at))}
    # Do not publish arbitrary upstream marketing/eligibility/after-sales text.
    # New public content requires explicit review if supplier supplied terms.
    # The queued draft retains the full source snapshot for the operator.
    title = re.sub('<[^>]*>', '', source['title']).strip()
    require(bool(title), 'Empty product title')
    raw = make_cover(source)
    filename = f"{source['id']}-{hashlib.sha256(raw).hexdigest()[:16]}.svg"
    asset = Path(upload_root) / 'catalog/ellaix-auto' / filename
    if asset.exists():
        require(asset.read_bytes() == raw, 'Asset collision')
    elif apply:
        asset.parent.mkdir(parents=True, exist_ok=True)
        # Public SVG files, but no source report/credential is exposed here.
        asset.parent.chmod(0o755)
        asset.write_bytes(raw)
        asset.chmod(0o644)
    cost = source['cost']; price = new_price(cost)
    pid = insert(db, 'products', dict(category_id=candidates.pop(), slug=f"ellaix-auto-{source['id']}",
        seo_meta_json=encoded({}), title_json=encoded({'zh-CN': title}),
        description_json=encoded({'zh-CN': '付款后自动交付，请在本站订单详情查看交付内容。'}),
        content_json=encoded({'zh-CN': '<p>付款后在本站订单详情领取交付内容。商品资格及使用说明待审核。</p>'}),
        instructions_json=encoded({'zh-CN': '请按本次订单交付内容使用，异常请联系本站客服。'}),
        price_amount=price, cost_price_amount=cost, wholesale_prices=encoded([]),
        images=encoded(['/uploads/catalog/ellaix-auto/' + filename]), tags=encoded(['自动交付']),
        purchase_type='guest', min_purchase_quantity=source['minimum'], max_purchase_quantity=source['maximum'],
        stock_display_mode='exact', fulfillment_type='upstream', manual_form_schema_json=encoded({}),
        manual_stock_total=0, manual_stock_locked=0, manual_stock_sold=0, payment_channel_ids='[]',
        is_affiliate_enabled=0, is_mapped=1, is_active=0, sort_order=0, created_at=at, updated_at=at))
    sid = insert(db, 'product_skus', dict(product_id=pid, sku_code=f"ELLAIX-{source['id']}", spec_values_json=encoded({}),
        price_amount=price, cost_price_amount=cost, manual_stock_total=0, manual_stock_locked=0, manual_stock_sold=0,
        is_active=1, sort_order=0, created_at=at, updated_at=at))
    mid = insert(db, 'product_mappings', dict(connection_id=cid, local_product_id=pid, upstream_product_id=source['id'],
        upstream_fulfillment_type='auto', upstream_status='active', is_active=1, stock_limit=0,
        last_synced_at=at, created_at=at, updated_at=at))
    insert(db, 'sku_mappings', dict(product_mapping_id=mid, local_sku_id=sid, upstream_sku_id=source['id'],
        upstream_price=cost, upstream_stock=source['stock'], upstream_is_active=1, stock_synced_at=at, created_at=at, updated_at=at))
    return (pid, mid), 'category_and_content_review' if category_review else 'content_review'


REGIONS = {
    'eg': ('埃及', '埃及', 'Egypt', 'EG', 'EGP'),
    'cl': ('智利', '智利', 'Chile', 'CL', 'CLP'),
    'ph': ('菲区', '菲區', 'Philippines', 'PH', 'PHP'),
    'us': ('美区', '美區', 'United States', 'US', 'USD'),
}


def regional_rules(groups):
    rules = {}
    used_sources = set()
    for group in groups:
        offers = {offer['id']: offer for offer in group['offers']}
        require(len(offers) == len(group['offers']) >= 2 and not used_sources.intersection(offers),
                'Overlapping regional offers')
        require(group['mapping_id'] not in rules and
                all(o['region'] in REGIONS and re.fullmatch('[0-9a-f]{64}', o['terms_sha256'])
                    for o in offers.values()), 'Invalid regional group')
        used_sources.update(offers)
        rules[group['mapping_id']] = {**group, 'offers': offers}
    return rules


def reviewed_offer(source, offer):
    return (source['id'] == offer['id'] and source['code'] == offer['code']
            and source['title'] == offer['title'] and source['category_id'] == offer['category_id']
            and source['category_name'] == offer['category_name']
            and hashlib.sha256(source['description'].strip().encode()).hexdigest() == offer['terms_sha256'])


def unfinished_orders(db, pid):
    # Procurement resolves the mapping when it submits the paid order. Pin the
    # route while a buyer can still pay or a supplier submission can complete.
    # CreatePayment checks the parent deadline under its write lock. Even after
    # expiry a pre-existing payment may deliver a late callback.
    return db.execute("""
        SELECT 1 FROM order_items i JOIN orders o ON o.id=i.order_id
        LEFT JOIN orders checkout ON checkout.id=COALESCE(NULLIF(o.parent_id,0),o.id)
        LEFT JOIN procurement_orders pr ON pr.local_order_id=o.id AND pr.deleted_at IS NULL
        WHERE i.product_id=? AND i.deleted_at IS NULL AND o.deleted_at IS NULL AND (
            pr.status IN ('pending','submitted','accepted') OR (pr.status='failed' AND pr.next_retry_at IS NOT NULL)
            OR (o.status NOT IN ('completed','delivered','fulfilled','canceled','cancelled','expired','refunded')
                AND NOT (o.status='pending_payment' AND COALESCE(checkout.status,'')='pending_payment'
                    AND COALESCE(julianday(o.expires_at)<=julianday('now'),0)
                    AND COALESCE(julianday(checkout.expires_at)<=julianday('now'),0)
                    AND o.paid_at IS NULL AND checkout.paid_at IS NULL
                    AND COALESCE(o.wallet_paid_amount,-1)=0 AND COALESCE(checkout.wallet_paid_amount,-1)=0
                    AND pr.id IS NULL AND NOT EXISTS
                        (SELECT 1 FROM payments pay WHERE pay.order_id IN (o.id,checkout.id)))))
        LIMIT 1""", (pid,)).fetchone() is not None


def regional_copy(product, sku, group, old, new):
    old_cn, old_tw, old_en, old_cc, old_currency = REGIONS[old['region']]
    cn, tw, en, cc, currency = REGIONS[new['region']]
    title = json.loads(product['title_json']).get('zh-CN', '')
    images = json.loads(product['images'])
    neutral_title = group.get('neutral_title')
    if (str(group['tier']) not in title or (old_cn not in title and title != neutral_title)
            or not images or images[0] != old['cover']):
        return None

    def replace_text(value, lang='zh-CN'):
        if isinstance(value, dict):
            return {k: replace_text(v, k if k in ('en-US', 'zh-TW', 'zh-CN') else lang) for k, v in value.items()}
        if isinstance(value, list):
            return [replace_text(v, lang) for v in value]
        if not isinstance(value, str):
            return value
        # Distinguish cross-references to the separate Philippine listing from
        # mentions of this listing's region. Leave HTML attributes and URLs intact.
        parts = re.split(r"""(<[^>]*>|https?://[^\s<>"']+)""", value)
        for i in range(0, len(parts), 2):
            part = parts[i].replace('菲区同倍数商品', '其他地区的同档商品')
            part = part.replace(old_cn + ' 5x 和菲区 5x', '不同地区的 5x')
            part = part.replace('它与埃及 Pro 5x 的档位标识不同，与菲区 Pro 25x 的渠道名称不同',
                                '它与 Pro 5x 的档位标识不同，同档商品也可能使用不同地区的渠道')
            part = part.replace(old_tw, tw if lang == 'zh-TW' or old_tw != old_cn else cn)
            part = part.replace(old_cn, tw if lang == 'zh-TW' else cn).replace(old_en, en)
            # USD in a plan denomination is independent of the redemption country.
            pair = r'(?<![A-Za-z0-9])' + old_cc + r'(\s*[/／]\s*)' + old_currency + r'(?![A-Za-z0-9])'
            parts[i] = re.sub(pair, lambda match: cc + match[1] + currency, part)
        return ''.join(parts)

    def changed_json(row, fields):
        changes = {}
        for field in fields:
            if not row[field]:
                continue
            current = json.loads(row[field])
            if current is None:
                continue
            changed = [new['cover'], *images[1:]] if field == 'images' else replace_text(current)
            if field == 'title_json' and neutral_title and changed.get('zh-CN') == neutral_title:
                changed['zh-CN'] = neutral_title.replace('｜自动发码', '｜' + cn + '｜自动发码')
            if field in ('instructions_json', 'content_json') and group.get('complete_region_info'):
                body = changed.get('zh-CN', '')
                if cn not in body:
                    changed['zh-CN'] = f'<h3>兑换地区</h3><p>本商品使用{cn}（{cc} / {currency}）兑换渠道。</p>' + body
            if neutral_title and field == 'description_json' and cn not in changed.get('zh-CN', ''):
                changed['zh-CN'] = f'兑换地区为{cn}（{cc} / {currency}）。' + changed.get('zh-CN', '')
            if neutral_title and field == 'tags' and not any(cn in tag for tag in changed):
                changed.append('ChatGPT ' + cn)
            if neutral_title and field == 'seo_meta_json':
                seo_title = changed.get('title', {})
                if seo_title.get('zh-CN') and cn not in seo_title['zh-CN']:
                    seo_title['zh-CN'] += '｜' + cn
            if current != changed:
                raw = encoded(changed)
                changes[field] = raw.encode() if isinstance(row[field], bytes) else raw
        return changes

    return (changed_json(product, ('title_json', 'description_json', 'content_json', 'instructions_json',
                                   'seo_meta_json', 'tags', 'images')), changed_json(sku, ('spec_values_json',)))


def regional_choice(db, group, uid, items, ids, state, product, sku, freeze):
    offers = group['offers']
    decision = dict(product_id=product['id'], current_source_id=uid, offers=[])
    eligible = []
    incomplete = False
    for candidate, offer in offers.items():
        source = items.get(candidate)
        reason = 'available'
        if candidate not in ids:
            reason = 'not_listed'
        elif source is None:
            reason = 'read_failed'
            incomplete = True
        elif not reviewed_offer(source, offer):
            reason = 'identity_or_terms_changed'
        elif not source['supported'] or not source['active'] or not source['stock']:
            reason = 'unavailable'
        else:
            eligible.append((amount(source['cost']), candidate != uid, candidate))
        decision['offers'].append(dict(source_id=candidate, region=offer['region'], status=reason,
                                       cost=source['cost'] if reason == 'available' else None))
    winner = min(eligible)[2] if eligible else None
    decision['lowest_source_id'] = winner
    changes = None
    if freeze:
        reason = 'selection_frozen'
    elif state['held']:
        reason = 'manual_hold'
    elif incomplete:
        reason = 'incomplete_quotes'
    elif uid not in ids and state['missing_count'] == 0:
        reason = 'missing_confirmation'
    elif winner is None:
        reason = 'no_available_offer'
    elif winner == uid:
        reason = 'already_lowest'
        if group.get('complete_region_info'):
            presentation = regional_copy(product, sku, group, offers[uid], offers[uid])
            if presentation is None:
                reason = 'presentation_review'
            elif any(presentation):
                changes = presentation
                reason = 'region_display_updated'
    elif unfinished_orders(db, product['id']):
        reason = 'open_orders'
    else:
        changes = regional_copy(product, sku, group, offers[uid], offers[winner])
        reason = 'switched' if changes is not None else 'presentation_review'
    decision['reason'] = reason
    return winner if changes is not None else uid, changes, decision


def regional_state(db, rules, mappings):
    # Discovery is keyed by supplier ID. Publication intent for a rotating
    # listing belongs to its fixed local mapping, even when two listings buy
    # from the same source. Import the existing hold on first activation.
    db.execute('''CREATE TABLE IF NOT EXISTS ellaix_regional_items (
        mapping_id INTEGER PRIMARY KEY, product_id INTEGER NOT NULL, source_id INTEGER NOT NULL,
        held INTEGER NOT NULL, auto_priced INTEGER NOT NULL, expected_active INTEGER, expected_updated TEXT,
        missing_count INTEGER NOT NULL, source_json TEXT, issue TEXT, first_seen TEXT NOT NULL, last_seen TEXT NOT NULL)''')
    # Order pricing builds the item before opening the SQLite write transaction.
    # If a switch won that race, let the checkout retry with the new instructions.
    # Compare decoded text: Go can serialize the same JSON with different escaping.
    db.execute('''CREATE TRIGGER IF NOT EXISTS ellaix_check_regional_checkout BEFORE INSERT ON order_items
        WHEN EXISTS (SELECT 1 FROM ellaix_regional_items r
            JOIN products p ON p.id=r.product_id JOIN orders o ON o.id=NEW.order_id
            WHERE r.product_id=NEW.product_id AND o.status='pending_payment'
            AND json_extract(CAST(NEW.instructions_json AS TEXT),'$."zh-CN"') IS NOT
                json_extract(CAST(p.instructions_json AS TEXT),'$."zh-CN"'))
        BEGIN SELECT RAISE(ABORT,'Regional product instructions changed. Refresh checkout.'); END''')
    for mid in rules:
        m = mappings.get(mid)
        if not m:
            continue
        fields = ('mapping_id,product_id,source_id,held,auto_priced,expected_active,expected_updated,'
                  'missing_count,source_json,issue,first_seen,last_seen')
        db.execute('INSERT OR IGNORE INTO ellaix_regional_items (' + fields + ') SELECT ' + fields +
                   ' FROM ellaix_catalog_items WHERE mapping_id=? AND product_id=? AND source_id=?',
                   (mid, m['local_product_id'], m['upstream_product_id']))
        db.execute('UPDATE ellaix_catalog_items SET mapping_id=NULL,product_id=NULL,held=0,auto_priced=0,'
                   'expected_active=NULL,expected_updated=NULL,missing_count=0,issue=NULL WHERE mapping_id=? '
                   'AND product_id=? AND source_id=?', (mid, m['local_product_id'], m['upstream_product_id']))


def reconcile(database, snapshot, upload_root, *, apply=False, groups=(), freeze_regions=False):
    age = (datetime.now(timezone.utc) - datetime.fromisoformat(snapshot['finished_at'])).total_seconds()
    require(-5 <= age <= 180, 'Stale snapshot')
    duration = (datetime.fromisoformat(snapshot['finished_at']) - datetime.fromisoformat(snapshot['at'])).total_seconds()
    require(0 <= duration <= 240, 'Invalid catalog read interval')
    items = {int(k): v for k, v in snapshot['items'].items()}
    ids = set(snapshot['ids'])
    require(len(ids) == len(snapshot['ids']) and set(items) <= ids, 'Invalid snapshot identities')
    at = stamp()
    with closing(sqlite3.connect(Path(database).resolve().as_uri() + '?mode=rw', uri=True, timeout=15)) as db:
        db.row_factory = sqlite3.Row
        db.execute('PRAGMA foreign_keys=ON'); db.execute('BEGIN IMMEDIATE')
        try:
            c = connection(db); schema(db)
            meta = db.execute('SELECT * FROM ellaix_catalog_meta WHERE id=1').fetchone()
            require(not meta or snapshot['at'] > meta['last_at'], 'Stale or overlapping cycle')
            baseline = meta is None
            all_mappings = {m['id']: dict(m) for m in db.execute(
                'SELECT * FROM product_mappings WHERE connection_id=? AND deleted_at IS NULL', (c['id'],))}
            rules = regional_rules(groups)
            if rules:
                regional_state(db, rules, all_mappings)
            if db.execute("SELECT 1 FROM sqlite_master WHERE name='ellaix_regional_items'").fetchone():
                enrolled = {r[0] for r in db.execute('SELECT mapping_id FROM ellaix_regional_items')}
                require(enrolled <= rules.keys(), 'Previously enabled regional rules missing')
            ordinary = [m for mid, m in all_mappings.items() if mid not in rules]
            mappings = {m['upstream_product_id']: m for m in ordinary}
            require(len(mappings) == len(ordinary), 'Duplicate unmanaged mappings')
            reserved = {uid for mid, group in rules.items() if mid in all_mappings for uid in group['offers']}
            jobs = [(m['upstream_product_id'], m, rules[mid]) for mid, m in all_mappings.items() if mid in rules]
            jobs.extend((uid, mappings.get(uid), None) for uid in sorted(ids | set(mappings)))
            changes, issues, decisions = [], [], []
            for uid, m, group in jobs:
                source = items.get(uid)
                table, key = ('ellaix_regional_items', 'mapping_id') if group else ('ellaix_catalog_items', 'source_id')
                state_row = db.execute(f'SELECT * FROM {table} WHERE {key}=?', (m['id'] if group else uid,)).fetchone()
                state = dict(state_row) if state_row else dict(source_id=uid, mapping_id=None, product_id=None,
                    held=0, auto_priced=0, expected_active=None, expected_updated=None, missing_count=0,
                    source_json=None, issue=None, first_seen=at, last_seen=at)
                if uid in ids and source is None and not group:
                    issues.append({'source_id': uid, 'reason': 'read_failed_preserved'})
                    continue
                if not m:
                    # Never recreate a soft-deleted mapping or a manually removed product.
                    tombstone = db.execute('SELECT 1 FROM product_mappings WHERE connection_id=? AND upstream_product_id=?', (c['id'], uid)).fetchone()
                    if uid in reserved:
                        state['issue'] = 'regional_candidate'
                    elif tombstone:
                        state['issue'] = 'removed_mapping_review'
                    elif source and source['active'] and source['stock'] > 0:
                        created, reason = new_product(db, c['id'], source, at, upload_root, apply, regional=bool(rules))
                        state['issue'] = reason
                        if created:
                            state['product_id'], state['mapping_id'] = created
                            state.update(held=1, auto_priced=1, expected_active=0, expected_updated=at)
                            changes.append({'source_id': uid, 'kind': 'new_draft', 'product_id': created[0], 'price': new_price(source['cost'])})
                    else:
                        state['issue'] = 'unsupported_or_unavailable'
                else:
                    p = db.execute('SELECT * FROM products WHERE id=? AND deleted_at IS NULL', (m['local_product_id'],)).fetchone()
                    skus = db.execute('SELECT * FROM product_skus WHERE product_id=? AND deleted_at IS NULL', (m['local_product_id'],)).fetchall()
                    links = db.execute('SELECT * FROM sku_mappings WHERE product_mapping_id=? AND deleted_at IS NULL', (m['id'],)).fetchall()
                    if not p or not m['is_active'] or p['fulfillment_type'] != 'upstream' or len(skus) != 1 or len(links) != 1 or links[0]['local_sku_id'] != skus[0]['id'] or links[0]['upstream_sku_id'] != uid:
                        issues.append({'source_id': uid, 'reason': 'mapping_disabled_or_changed'}); continue
                    p, sku, link = dict(p), dict(skus[0]), dict(links[0])
                    if state['mapping_id'] is not None:
                        require((state['mapping_id'], state['product_id']) == (m['id'], p['id']), 'Mapping identity changed')
                    else:
                        state.update(mapping_id=m['id'], product_id=p['id'], held=int(not p['is_active']),
                                     expected_active=p['is_active'], expected_updated=p['updated_at'])
                    # An operator can release a hold by publishing the draft in admin.
                    if p['is_active'] and state['held']:
                        state['held'] = 0; state['issue'] = None
                    elif not p['is_active'] and (state['expected_active'] or p['updated_at'] != state['expected_updated']):
                        state['held'] = 1
                    pv, sv = {}, {}
                    if group:
                        if (p['id'] != group['product_id'] or p['slug'] != group['slug'] or sku['id'] != group['sku_id']
                                or uid not in group['offers'] or state['source_id'] != uid
                                or m['upstream_fulfillment_type'] != 'auto'):
                            issues.append({'product_id': p['id'], 'reason': 'regional_mapping_review'})
                            continue
                        selected, presentation, decision = regional_choice(db, group, uid, items, ids, state, p, sku, freeze_regions)
                        decisions.append(decision)
                        if presentation is not None:
                            pv, sv = presentation
                        if selected != uid:
                            changes.append(dict(source_id=selected, previous_source_id=uid, product_id=p['id'],
                                                sku_id=sku['id'], kind='regional_source_switched', cost=items[selected]['cost']))
                            update(db, 'product_mappings', m['id'], {'upstream_product_id': selected})
                            update(db, 'sku_mappings', link['id'], {'upstream_sku_id': selected})
                            uid, source = selected, items[selected]
                            state.update(source_id=uid, missing_count=0, source_json=None)
                        elif presentation is not None:
                            changes.append(dict(source_id=uid, product_id=p['id'], kind='region_display_updated'))
                        elif uid in ids and source is None:
                            issues.append({'source_id': uid, 'reason': 'read_failed_preserved'})
                            continue
                        elif source and not reviewed_offer(source, group['offers'][uid]):
                            source = {**source, 'active': False, 'stock': 0, 'cost': None}
                    prior = json.loads(state['source_json']) if state['source_json'] else None
                    if source and prior and source_fingerprint(source) != source_fingerprint(prior):
                        event(db, at, uid, 'source_changed', {'before': source_fingerprint(prior), 'after': source_fingerprint(source)})
                        changes.append({'source_id': uid, 'kind': 'source_changed'})
                    state['missing_count'] = state['missing_count'] + 1 if uid not in ids else 0
                    # Missing list entry must repeat; explicit unsupported/inactive detail applies now.
                    unavailable = (source is not None and not source['active']) or state['missing_count'] >= 2
                    if uid not in ids and not unavailable:
                        state['issue'] = 'missing_confirmation'
                    else:
                        active = bool(source and source['active'])
                        stock = source['stock'] if active else 0
                        if m['stock_limit'] > 0:
                            stock = min(stock, m['stock_limit'])
                        new_active = int(active and not state['held'])
                        if p['is_active'] != new_active:
                            pv['is_active'] = new_active
                            changes.append({'source_id': uid, 'kind': 'restored' if new_active else 'unavailable'})
                        if active:
                            cost = source['cost']; amount(cost)
                            if Decimal(str(p['cost_price_amount'])) != Decimal(cost): pv['cost_price_amount'] = cost
                            if Decimal(str(sku['cost_price_amount'])) != Decimal(cost): sv['cost_price_amount'] = cost
                            # Retail price never changes after initial creation, even for new drafts.
                            for field, value in [('min_purchase_quantity', source['minimum']), ('max_purchase_quantity', source['maximum'])]:
                                if p[field] != value: pv[field] = value
                            if Decimal(str(sku['price_amount'])) <= Decimal(cost):
                                state['issue'] = 'cost_at_or_above_retail'
                                pv['is_active'] = 0
                            elif state['issue'] not in ('content_review', 'category_and_content_review'):
                                state['issue'] = None
                            if 'cost_price_amount' in pv or 'cost_price_amount' in sv:
                                changes.append({'source_id': uid, 'kind': 'cost_changed', 'cost': cost})
                        else:
                            state['issue'] = 'supplier_unavailable'
                        if sku['is_active'] != int(active): sv['is_active'] = int(active)
                        if pv: update(db, 'products', p['id'], {**pv, 'updated_at': at})
                        if sv: update(db, 'product_skus', sku['id'], {**sv, 'updated_at': at})
                        update(db, 'sku_mappings', link['id'], dict(upstream_stock=stock, upstream_is_active=int(active),
                            upstream_price=source['cost'] if active else link['upstream_price'], stock_synced_at=at, updated_at=at))
                        update(db, 'product_mappings', m['id'], dict(upstream_status='active' if active else 'inactive', last_synced_at=at, updated_at=at))
                        state['expected_active'] = pv.get('is_active', p['is_active'])
                        state['expected_updated'] = at if pv else p['updated_at']
                if source:
                    state['source_json'] = encoded(source)
                state['last_seen'] = at
                if state['issue']: issues.append({'source_id': uid, 'reason': state['issue']})
                columns = list(state)
                db.execute(f'INSERT INTO {table} (' + ','.join(columns) + ') VALUES (' + ','.join('?' for _ in columns) +
                           f') ON CONFLICT({key}) DO UPDATE SET ' + ','.join(k + '=excluded.' + k for k in columns if k != key), list(state.values()))
            for change in changes:
                if change['kind'] != 'source_changed': event(db, at, change['source_id'], change['kind'], change)
            # Bounded retained audit trail; source baselines are never pruned.
            db.execute('DELETE FROM ellaix_catalog_events WHERE id NOT IN (SELECT id FROM ellaix_catalog_events ORDER BY id DESC LIMIT 5000)')
            db.execute('INSERT INTO ellaix_catalog_meta VALUES (1,?) ON CONFLICT(id) DO UPDATE SET last_at=excluded.last_at', (snapshot['at'],))
            require(not db.execute('PRAGMA foreign_key_check').fetchone(), 'Foreign key violation')
            report = dict(at=at, status='partial' if snapshot['failures'] else 'synced', baseline=baseline,
                connection_id=c['id'], catalog_count=len(ids), mapped_count=len(all_mappings), changes=changes,
                regional_selections=decisions,
                issues=issues, failures=snapshot['failures'], applied=apply, existing_prices_preserved=True,
                purchase_endpoint_called=False, new_price_rule='cost * 1.22, ceiling to cents')
            db.commit() if apply else db.rollback()
            return report
        except BaseException:
            db.rollback(); raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--database', type=Path, required=True)
    parser.add_argument('--config-file', type=Path, required=True)
    parser.add_argument('--report-file', type=Path, required=True)
    parser.add_argument('--upload-root', type=Path, required=True)
    parser.add_argument('--regional-offers', type=Path, help='Reviewed equivalent regional offers for stable listings')
    parser.add_argument('--regional-product', type=int, action='append', help='Enable only the specified local product')
    parser.add_argument('--freeze-regional-selection', action='store_true', help='Keep current regional routes while syncing their cost and stock')
    parser.add_argument('--apply', action='store_true')
    args = parser.parse_args()
    report = None
    try:
        with closing(sqlite3.connect(args.database.resolve().as_uri() + '?mode=ro', uri=True)) as db:
            db.row_factory = sqlite3.Row; conn = connection(db)
        snapshot = fetch(Supplier(conn, args.config_file))
        groups = json.loads(args.regional_offers.read_text('utf-8')) if args.regional_offers else []
        if args.regional_product:
            groups = [g for g in groups if g['product_id'] in args.regional_product]
            require({g['product_id'] for g in groups} == set(args.regional_product), 'Unknown regional product')
        report = reconcile(args.database, snapshot, args.upload_root, apply=args.apply, groups=groups,
                           freeze_regions=args.freeze_regional_selection)
    except Exception as error:
        report = dict(at=stamp(), status='failed', error_type=type(error).__name__, purchase_endpoint_called=False)
    args.report_file.parent.mkdir(parents=True, exist_ok=True)
    temporary = args.report_file.with_suffix('.tmp')
    temporary.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', 'utf-8')
    temporary.replace(args.report_file)
    print(encoded(report), flush=True)
    return 0 if report['status'] == 'synced' else 1


if __name__ == '__main__':
    sys.exit(main())
