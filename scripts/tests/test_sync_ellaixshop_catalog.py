"""Isolated supplier lifecycle and transaction regressions. No real network/orders."""
import copy
from contextlib import closing
from datetime import datetime, timezone, timedelta
import importlib.util
import hashlib
import json
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('catalog_sync', ROOT / 'scripts/sync-ellaixshop-catalog.py')
sync = importlib.util.module_from_spec(spec); spec.loader.exec_module(sync)

DDL = '''
CREATE TABLE categories (id INTEGER PRIMARY KEY,parent_id,slug UNIQUE,name_json,icon,sort_order,is_active,created_at,deleted_at);
CREATE TABLE products (id INTEGER PRIMARY KEY,category_id,slug UNIQUE,seo_meta_json,title_json,description_json,content_json,instructions_json,
 price_amount NUMERIC,cost_price_amount NUMERIC,wholesale_prices,images,tags,purchase_type,min_purchase_quantity DEFAULT 0,max_purchase_quantity DEFAULT 0,
 stock_display_mode,fulfillment_type,manual_form_schema_json,manual_stock_total DEFAULT 0,manual_stock_locked DEFAULT 0,manual_stock_sold DEFAULT 0,
 payment_channel_ids,is_affiliate_enabled,is_mapped,is_active,sort_order,created_at,updated_at,deleted_at);
CREATE TABLE product_skus (id INTEGER PRIMARY KEY,product_id,sku_code,spec_values_json,price_amount NUMERIC,cost_price_amount NUMERIC,
 manual_stock_total,manual_stock_locked,manual_stock_sold,is_active,sort_order,created_at,updated_at,deleted_at);
CREATE TABLE site_connections (id INTEGER PRIMARY KEY,base_url,api_key,protocol,status,auto_sync_price,exchange_rate,deleted_at);
CREATE TABLE product_mappings (id INTEGER PRIMARY KEY,connection_id,local_product_id,upstream_product_id,upstream_fulfillment_type,
 upstream_status,is_active,last_synced_at,created_at,updated_at,deleted_at,stock_limit DEFAULT 0);
CREATE TABLE sku_mappings (id INTEGER PRIMARY KEY,product_mapping_id,local_sku_id,upstream_sku_id,upstream_price NUMERIC,upstream_stock,
 upstream_is_active,stock_synced_at,created_at,updated_at,deleted_at);
CREATE TABLE orders (id INTEGER PRIMARY KEY,cost NUMERIC,delivery);
CREATE TABLE order_items (id INTEGER PRIMARY KEY,cost NUMERIC);
CREATE TABLE procurement_orders (id INTEGER PRIMARY KEY,cost NUMERIC,status);
INSERT INTO site_connections VALUES (1,'https://ellaixshop.com','1039','acg-faka','active',0,1,NULL);
INSERT INTO categories VALUES(24,0,'sms-verification','{"zh-CN":"短信接码"}','',80,1,'old',NULL);
INSERT INTO products(id,category_id,slug,title_json,content_json,images,price_amount,cost_price_amount,fulfillment_type,is_mapped,is_active,updated_at)
 VALUES(74,24,'ellaix-openai-us-sms','{"zh-CN":"Local title"}','curated text','transparent.svg',8.88,3,'upstream',1,1,'old');
INSERT INTO product_skus(id,product_id,sku_code,price_amount,cost_price_amount,is_active,manual_stock_locked,manual_stock_sold) VALUES(74,74,'SMS',8.88,3,1,2,5);
INSERT INTO product_mappings(id,connection_id,local_product_id,upstream_product_id,upstream_fulfillment_type,upstream_status,is_active) VALUES(40,1,74,108,'auto','active',1);
INSERT INTO sku_mappings(id,product_mapping_id,local_sku_id,upstream_sku_id,upstream_price,upstream_stock,upstream_is_active) VALUES(40,40,74,108,3,10,1);
INSERT INTO orders VALUES(1,3,'private old delivery');
INSERT INTO order_items VALUES(1,3);
INSERT INTO procurement_orders VALUES(1,3,'delivered');
'''


def item(uid=108, **changes):
    return dict(id=uid, code='code-'+str(uid), title='短信卡 & <公开标题>', category_id=10,
        category_name='短信接码', description='supplier copy', minimum=1, maximum=1,
        supported=True, active=True, stock=20, cost='3.00', **changes)


class CatalogTests(unittest.TestCase):
    def setUp(self):
        temp_root = ROOT / 'deployment/local/catalog-sync-tests'
        temp_root.mkdir(parents=True, exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(dir=temp_root); self.folder = Path(self.temp.name)
        self.db = self.folder / 'shop.db'; self.counter = 0
        with closing(sqlite3.connect(self.db)) as db: db.executescript(DDL)

    def tearDown(self):
        self.temp.cleanup()

    def read(self, sql):
        with closing(sqlite3.connect(self.db)) as db: return db.execute(sql).fetchall()

    def write(self, sql):
        with closing(sqlite3.connect(self.db)) as db:
            db.execute(sql); db.commit()

    def snapshot(self, values):
        self.counter += 1
        now = datetime.now(timezone.utc) + timedelta(microseconds=self.counter)
        return dict(at=now.isoformat(), finished_at=now.isoformat(), ids=[v['id'] for v in values],
                    items={v['id']: v for v in values}, failures=[])

    def run_cycle(self, values, apply=True):
        return sync.reconcile(self.db, self.snapshot(values), self.folder/'uploads', apply=apply)

    def test_cost_stock_limits_and_history_not_retail_or_content(self):
        source = item(); source.update(cost='4.00', stock=99, maximum=2)
        self.write('UPDATE product_mappings SET stock_limit=7')
        self.run_cycle([source])
        self.assertEqual(self.read('SELECT price_amount,cost_price_amount,content_json,images,max_purchase_quantity FROM products'), [(8.88,4,'curated text','transparent.svg',2)])
        self.assertEqual(self.read('SELECT upstream_stock,upstream_price FROM sku_mappings'), [(7,4)])
        self.assertEqual(self.read('SELECT cost,delivery FROM orders'), [(3,'private old delivery')])
        self.assertEqual(self.read('SELECT cost FROM order_items'), [(3,)])
        self.assertEqual(self.read('SELECT cost,status FROM procurement_orders'), [(3,'delivered')])
        self.assertEqual(self.read('SELECT manual_stock_locked,manual_stock_sold FROM product_skus'), [(2,5)])

    def test_missing_twice_then_restore(self):
        self.run_cycle([item()]); self.run_cycle([])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(1,)])
        self.run_cycle([])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(0,)])
        self.run_cycle([item()])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(1,)])

    def test_manual_off_never_restored(self):
        self.run_cycle([item()])
        self.write("UPDATE products SET is_active=0,updated_at='operator'")
        self.run_cycle([item()]); self.run_cycle([]); self.run_cycle([]); self.run_cycle([item()])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(0,)])

    def test_manual_edit_while_auto_off_holds(self):
        self.run_cycle([item()]); self.run_cycle([]); self.run_cycle([])
        self.write("UPDATE products SET updated_at='operator'")
        self.run_cycle([item()])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(0,)])

    def test_initial_inactive_preserved(self):
        self.write('UPDATE products SET is_active=0')
        self.run_cycle([item()]); self.run_cycle([item()])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(0,)])

    def test_stock_zero_does_not_rewrite_manual_publication(self):
        source = item(); source['stock'] = 0
        self.run_cycle([source])
        self.assertEqual(self.read('SELECT is_active FROM products'), [(1,)])
        self.assertEqual(self.read('SELECT upstream_stock FROM sku_mappings'), [(0,)])

    def test_explicit_unsupported_blocks_and_recovers(self):
        self.run_cycle([item()]); source=item(); source.update(active=False, supported=False, cost=None, stock=0)
        self.run_cycle([source]); self.assertEqual(self.read('SELECT is_active FROM products'), [(0,)])
        self.run_cycle([item()]); self.assertEqual(self.read('SELECT is_active FROM products'), [(1,)])

    def test_cost_exceeds_retail_holds_then_recovers_without_repricing(self):
        source=item(); source['cost']='9.00'; self.run_cycle([source])
        self.assertEqual(self.read('SELECT is_active,price_amount FROM products'), [(0,8.88)])
        self.run_cycle([item()]); self.assertEqual(self.read('SELECT is_active FROM products'), [(1,)])

    def test_new_draft_unique_classified_priced_transparent(self):
        self.run_cycle([item()]); new=item(109); new['cost']='3.01'
        self.run_cycle([item(),new]); self.run_cycle([item(),new])
        self.assertEqual(self.read("SELECT is_active,price_amount,category_id FROM products WHERE slug='ellaix-auto-109'"), [(0,3.68,24)])
        self.assertEqual(self.read('SELECT count(*) FROM product_mappings'), [(2,)])
        assets=list((self.folder/'uploads').rglob('*.svg')); self.assertEqual(len(assets),1)
        svg=ET.parse(assets[0]); self.assertEqual(svg.getroot().tag,'{http://www.w3.org/2000/svg}svg')

    def test_unknown_category_draft_disabled_review_category(self):
        self.run_cycle([item()]); new=item(109); new['category_id']=99
        self.run_cycle([item(),new])
        self.assertEqual(self.read("SELECT c.is_active,p.is_active FROM products p JOIN categories c ON c.id=p.category_id WHERE p.slug='ellaix-auto-109'"),[(0,0)])

    def test_initial_unmapped_becomes_draft_without_duplicate(self):
        self.run_cycle([item(),item(109)]); self.run_cycle([item(),item(109)])
        self.assertEqual(self.read('SELECT count(*) FROM products'),[(2,)])

    def test_failed_baseline_item_deferred_until_verified(self):
        snap=self.snapshot([item(),item(109)]); del snap['items'][109]; snap['failures']=[{'source_id':109}]
        sync.reconcile(self.db,snap,self.folder/'uploads',apply=True)
        self.assertEqual(self.read('SELECT count(*) FROM products'),[(1,)])
        self.run_cycle([item(),item(109)])
        self.assertEqual(self.read('SELECT count(*) FROM products'),[(2,)])

    def test_unsupported_new_later_supported_gets_draft(self):
        self.run_cycle([item()]); new=item(109); new.update(active=False,supported=False,cost=None)
        self.run_cycle([item(),new]); self.run_cycle([item(),item(109)])
        self.assertEqual(self.read('SELECT count(*) FROM products'),[(2,)])

    def test_failed_item_keeps_stock_and_cost(self):
        self.run_cycle([item()]); snap=self.snapshot([item()]); snap['items']={}; snap['failures']=[{'source_id':108}]
        sync.reconcile(self.db,snap,self.folder/'uploads',apply=True)
        self.assertEqual(self.read('SELECT upstream_stock,upstream_price FROM sku_mappings'),[(20,3)])

    def test_stale_duplicate_and_dry_run(self):
        snap=self.snapshot([item()]); sync.reconcile(self.db,snap,self.folder/'uploads',apply=False)
        self.assertEqual(self.read("SELECT count(*) FROM sqlite_master WHERE name LIKE 'ellaix_catalog_%'"),[(0,)])
        sync.reconcile(self.db,snap,self.folder/'uploads',apply=True)
        with self.assertRaises(ValueError): sync.reconcile(self.db,snap,self.folder/'uploads',apply=True)
        snap=self.snapshot([item()]); snap['finished_at']=(datetime.now(timezone.utc)-timedelta(hours=1)).isoformat()
        with self.assertRaises(ValueError): sync.reconcile(self.db,snap,self.folder/'uploads',apply=True)

    def test_rollback_failure_preserves_all_rows(self):
        before=self.read('SELECT * FROM products')
        with patch.object(sync,'event',side_effect=RuntimeError('simulated')):
            source=item(); source['cost']='4.00'
            with self.assertRaises(RuntimeError): self.run_cycle([source])
        self.assertEqual(self.read('SELECT * FROM products'),before)
        self.assertEqual(self.read("SELECT count(*) FROM sqlite_master WHERE name LIKE 'ellaix_catalog_%'"),[(0,)])

    def test_retail_not_repriced_after_draft_creation(self):
        self.run_cycle([item()]); new=item(109); self.run_cycle([item(),new])
        new['cost']='3.10'; self.run_cycle([item(),new])
        self.assertEqual(self.read("SELECT price_amount,cost_price_amount FROM products WHERE slug='ellaix-auto-109'"),[(3.66,3.1)])

    def test_source_copy_change_recorded_not_overwritten(self):
        self.run_cycle([item()]); new=item(); new['description']='new restrictions'; self.run_cycle([new])
        self.assertEqual(self.read('SELECT content_json FROM products'),[('curated text',)])
        self.assertTrue(self.read("SELECT 1 FROM ellaix_catalog_events WHERE kind='source_changed'"))

    def test_deleted_mapping_never_reimported(self):
        self.run_cycle([item()]); self.write("UPDATE product_mappings SET deleted_at='operator'")
        self.run_cycle([item()]); self.assertEqual(self.read('SELECT count(*) FROM products'),[(1,)])

    def test_disabled_mapping_untouched(self):
        self.write('UPDATE product_mappings SET is_active=0')
        before=self.read('SELECT * FROM products'); self.run_cycle([item()])
        self.assertEqual(self.read('SELECT * FROM products'),before)


class RegionalTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.folder = Path(self.temp.name)
        self.path = self.folder / 'shop.db'
        self.db = sqlite3.connect(self.path)
        self.addCleanup(self.db.close)
        self.db.executescript(DDL)
        self.db.executescript("""
            ALTER TABLE order_items ADD order_id INTEGER;
            ALTER TABLE order_items ADD product_id INTEGER;
            ALTER TABLE order_items ADD deleted_at TEXT;
            ALTER TABLE order_items ADD instructions_json;
            ALTER TABLE orders ADD status TEXT;
            ALTER TABLE orders ADD deleted_at TEXT;
            ALTER TABLE orders ADD parent_id INTEGER;
            ALTER TABLE orders ADD expires_at TEXT;
            ALTER TABLE orders ADD paid_at TEXT;
            ALTER TABLE orders ADD wallet_paid_amount NUMERIC DEFAULT 0;
            CREATE TABLE payments(id INTEGER PRIMARY KEY,order_id INTEGER,status TEXT);
            ALTER TABLE procurement_orders ADD local_order_id INTEGER;
            ALTER TABLE procurement_orders ADD next_retry_at TEXT;
            ALTER TABLE procurement_orders ADD deleted_at TEXT;
            CREATE TABLE user_product_prices(user_id, product_id, sku_id, price_amount);
            CREATE TABLE member_level_prices(level_id, product_id, sku_id, price_amount);
            INSERT INTO user_product_prices VALUES(1,37,0,648),(1,37,37,638),(9,45,45,660);
            INSERT INTO member_level_prices VALUES(2,37,37,650);
        """)
        self.groups = {g['product_id']: g for g in json.loads((ROOT/'docs/catalog/regional-pro/offers.json').read_text('utf-8'))}
        self.group = self.groups[37]
        self.items = {}
        for offer, cost in zip(self.group['offers'], ('610', '595', '630')):
            description = f"reviewed terms for {offer['region']}"
            offer['terms_sha256'] = hashlib.sha256(description.encode()).hexdigest()
            self.items[offer['id']] = dict(id=offer['id'], code=offer['code'], category_id=offer['category_id'],
                category_name=offer['category_name'], title=offer['title'], description=description, cost=cost,
                supported=True, active=True, stock=10, minimum=1, maximum=100)
        self.listing(37, 9, 92, True)
        self.listing(45, 13, 6, True)
        self.db.commit()

    def listing(self, pid, mid, uid, active):
        offer = next(o for o in self.group['offers'] if o['id'] == uid)
        name = sync.REGIONS[offer['region']][0]
        tier = self.group['tier']
        title = sync.encoded({'zh-CN': self.group.get('neutral_title') or f'ChatGPT Pro {tier}美金 兑换码｜{name}｜自动发码'})
        details = sync.encoded({'zh-CN':'<a href="/products/chatgpt-pro-100-egypt">埃及 EG／EGP</a>。'
                                '若您对照的是菲区同倍数商品。埃及 5x 和菲区 5x 可以只凭相同倍数随意替换吗？'})
        self.db.execute("""INSERT INTO products(id,slug,title_json,description_json,content_json,instructions_json,
            seo_meta_json,images,tags,price_amount,cost_price_amount,fulfillment_type,is_mapped,is_active,updated_at)
            VALUES(?,?,?,?,?,?,?,?,?,680,610,'upstream',1,?,'old')""",
            (pid,self.group['slug'] if pid==self.group['product_id'] else 'regional-other-'+str(pid),title,title,details,details,
             sync.encoded({'title':json.loads(title)}),sync.encoded([offer['cover'],'/other.jpg']),
             sync.encoded(['ChatGPT'+name]),int(active)))
        self.db.execute("""INSERT INTO product_skus(id,product_id,sku_code,spec_values_json,price_amount,cost_price_amount,is_active)
            VALUES(?,?,'STABLE','{}',680,610,1)""",(pid,pid))
        self.db.execute("""INSERT INTO product_mappings(id,connection_id,local_product_id,upstream_product_id,
            upstream_fulfillment_type,upstream_status,is_active,stock_limit) VALUES(?,1,?,?,'auto','active',1,4)""",(mid,pid,uid))
        self.db.execute("""INSERT INTO sku_mappings(id,product_mapping_id,local_sku_id,upstream_sku_id,upstream_price,upstream_stock)
            VALUES(?,?,?,?,610,4)""",(mid,mid,pid,uid))

    def query(self, sql):
        return self.db.execute(sql).fetchall()

    def cycle(self, *, failed=(), apply=True, groups=None, freeze=False):
        self.db.commit()
        now = sync.stamp()
        snap = dict(at=now, finished_at=now, ids=list(self.items), items={k:v for k,v in self.items.items() if k not in failed},
                    failures=[{'source_id':k, 'error_type':'timeout'} for k in failed])
        return sync.reconcile(self.path,snap,self.folder/'uploads',apply=apply,
                              groups=[self.group] if groups is None else groups,freeze_regions=freeze)

    def route(self):
        return self.query('SELECT m.upstream_product_id,sm.upstream_sku_id FROM product_mappings m '
                          'JOIN sku_mappings sm ON sm.product_mapping_id=m.id WHERE m.id=9')[0]

    def add_plan(self, pid, costs):
        self.group = self.groups[pid]
        for offer, cost in zip(self.group['offers'], costs):
            description = 'ordinary monthly activation ' + str(offer['id'])
            offer['terms_sha256'] = hashlib.sha256(description.encode()).hexdigest()
            self.items[offer['id']] = dict(id=offer['id'],code=offer['code'],category_id=offer['category_id'],
                category_name=offer['category_name'],title=offer['title'],description=description,cost=cost,
                supported=True,active=True,stock=10,minimum=1,maximum=100)
        self.listing(pid,self.group['mapping_id'],self.group['offers'][0]['id'],True)
        self.db.execute('UPDATE products SET tags=?,instructions_json=?,content_json=? WHERE id=?',
                        ('[]',sync.encoded({'zh-CN':'原交付指引'}),sync.encoded({'zh-CN':'原条款，套餐面额 200 USD'}),pid))

    def test_plus_ordinary_ignores_half_price_and_account_offers(self):
        self.add_plan(30,('107','114','140'))
        for uid in (111,164):
            self.items[uid]={**self.items[5], 'id':uid, 'title':'半价资格／成品号', 'cost':'50'}
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'region_display_updated')
        self.assertIn('菲区',self.query('SELECT title_json FROM products WHERE id=30')[0][0])
        self.items[110]['cost']='96'
        self.assertEqual(self.cycle()['regional_selections'][0]['lowest_source_id'],110)
        fields=self.query('SELECT title_json,description_json,instructions_json,content_json,tags,images FROM products WHERE id=30')[0]
        for value in fields[:-1]:
            self.assertIn('埃及',value)
            self.assertNotIn('菲区',value)
        self.assertIn('EG / EGP',fields[2])
        self.assertIn('原交付指引',fields[2])
        self.assertEqual(json.loads(fields[-1])[0],self.group['offers'][0]['cover'])
        self.assertEqual(self.query('SELECT upstream_product_id FROM product_mappings WHERE id=2'),[(110,)])
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'already_lowest')

    def test_pro200_waits_for_listed_offer_and_keeps_dollar_denomination(self):
        self.add_plan(31,('980','900'))
        us=self.items.pop(95)
        self.items[7]={**self.items[55],'id':7,'title':'Pro200未到期续费绑卡','cost':'400'}
        self.assertEqual(self.cycle()['regional_selections'][0]['lowest_source_id'],55)
        self.items[95]=us
        self.assertEqual(self.cycle()['regional_selections'][0]['lowest_source_id'],95)
        self.assertIn('US / USD',self.query('SELECT instructions_json FROM products WHERE id=31')[0][0])
        self.items[55]['cost']='890'
        self.cycle()
        body,instructions=self.query('SELECT content_json,instructions_json FROM products WHERE id=31')[0]
        self.assertIn('200 USD',body)
        self.assertIn('PH / PHP',instructions)
        self.assertNotIn('US / USD',instructions)

    def test_switch_keeps_each_price_and_history_and_updates_customer_copy(self):
        protected = ('user_product_prices','member_level_prices','orders','order_items','procurement_orders')
        before = {t:self.query('SELECT * FROM '+t) for t in protected}
        self.listing(96,62,57,False)
        result = self.cycle()
        self.assertEqual(self.route(),(57,57))
        self.assertEqual(result['regional_selections'][0]['reason'],'switched')
        self.assertEqual(before,{t:self.query('SELECT * FROM '+t) for t in protected})
        self.assertEqual(self.query('SELECT price_amount,cost_price_amount,is_active FROM products WHERE id=37'),[(680,595,1)])
        self.assertEqual(self.query('SELECT id,sku_code,price_amount,cost_price_amount FROM product_skus WHERE id=37'),[(37,'STABLE',680,595)])
        self.assertEqual(self.query('SELECT upstream_stock FROM sku_mappings WHERE id=9'),[(4,)])
        self.assertEqual(self.query('SELECT is_active FROM products WHERE id=96'),[(0,)])
        title,contents,images = self.query('SELECT title_json,content_json,images FROM products WHERE id=37')[0]
        self.assertIn('智利',json.loads(title)['zh-CN'])
        self.assertIn('智利 CL／CLP',contents)
        self.assertIn('/products/chatgpt-pro-100-egypt',contents)
        self.assertEqual(json.loads(images),[self.group['offers'][1]['cover'],'/other.jpg'])
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'already_lowest')
        self.assertEqual(self.query("SELECT count(*) FROM ellaix_catalog_events WHERE kind='regional_source_switched'"),[(1,)])

    def test_shared_philippine_route_and_return_when_cost_moves(self):
        self.items[6]['cost']='580'
        self.cycle()
        self.assertEqual(self.route(),(6,6))
        self.assertEqual(self.query('SELECT upstream_product_id FROM product_mappings WHERE id=13'),[(6,)])
        self.assertEqual(self.query('SELECT count(*) FROM products'),[(3,)])
        self.items[92]['cost']='570'
        self.cycle()
        self.assertEqual(self.route(),(92,92))
        self.assertIn('埃及 EG／EGP',self.query('SELECT instructions_json FROM products WHERE id=37')[0][0])
        self.assertEqual(self.query('SELECT upstream_product_id FROM product_mappings WHERE id=13'),[(6,)])

    def test_existing_hold_and_later_explicit_publication(self):
        self.items[57]['stock']=0
        self.cycle(groups=[])
        self.db.execute("UPDATE products SET is_active=0,updated_at='operator' WHERE id=37")
        self.items[57]['stock']=10
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'manual_hold')
        self.assertEqual(self.route(),(92,92))
        self.db.execute('UPDATE products SET is_active=1 WHERE id=37')
        self.cycle()
        self.assertEqual(self.route(),(57,57))

    def test_auto_paused_listing_can_recover_on_cheaper_offer(self):
        for v in self.items.values():v['cost']='690'
        self.cycle(groups=[])
        self.assertEqual(self.query('SELECT is_active FROM products WHERE id=37'),[(0,)])
        self.items[57]['cost']='590'
        self.cycle()
        self.assertEqual(self.query('SELECT is_active FROM products WHERE id=37'),[(1,)])
        self.assertEqual(self.route(),(57,57))

    def test_open_order_and_inflight_procurement_pin_source(self):
        self.db.execute("UPDATE orders SET status='pending_payment' WHERE id=1")
        self.db.execute("UPDATE order_items SET product_id=37,order_id=1")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.assertEqual(self.route(),(92,92))
        self.db.execute("UPDATE orders SET status='completed'")
        self.db.execute("UPDATE procurement_orders SET local_order_id=1,status='submitted'")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.db.execute("UPDATE procurement_orders SET status='fulfilled'")
        self.cycle()
        self.assertEqual(self.route(),(57,57))

    def test_equal_cost_stockout_and_failed_quote(self):
        self.assertEqual(self.cycle(failed=[6])['regional_selections'][0]['reason'],'incomplete_quotes')
        self.items[57]['cost']='610'
        self.cycle()
        self.assertEqual(self.route(),(92,92))
        self.items[92]['stock']=0
        self.cycle()
        self.assertEqual(self.route(),(57,57))
        self.items[92]['stock']=9
        self.cycle()
        self.assertEqual(self.route(),(57,57))
        self.items[57]['cost']='600'
        self.cycle(failed=[57])
        self.assertEqual(self.query('SELECT cost_price_amount FROM products WHERE id=37'),[(610,)])

    def test_expired_checkout_without_payment_does_not_block_or_modify_order(self):
        self.db.execute("INSERT INTO orders(id,status,expires_at) VALUES(2,'pending_payment','2000-01-01')")
        self.db.execute("UPDATE orders SET status='pending_payment',expires_at='2000-01-01',parent_id=2 WHERE id=1")
        self.db.execute('UPDATE order_items SET product_id=37,order_id=1')
        self.db.execute("INSERT INTO payments(order_id,status) VALUES(2,'expired')")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.db.execute('DELETE FROM payments')
        self.db.execute("UPDATE orders SET expires_at=NULL WHERE id=2")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.db.execute("UPDATE orders SET expires_at='2999-01-01' WHERE id=2")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.db.execute("UPDATE orders SET expires_at='2000-01-01',wallet_paid_amount=10 WHERE id=2")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'open_orders')
        self.db.execute('UPDATE orders SET wallet_paid_amount=0 WHERE id=2')
        before=self.query('SELECT * FROM orders ORDER BY id')
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'switched')
        self.assertEqual(self.route(),(57,57))
        self.assertEqual(self.query('SELECT * FROM orders ORDER BY id'),before)

    def test_changed_terms_identity_or_renewal_not_substituted(self):
        self.items[57]['title']='Pro 100 未到期续费'
        self.items[92]['description']='different entitlement'
        self.items[6]['code']='new code'
        self.cycle()
        self.assertEqual(self.route(),(92,92))
        self.assertEqual(self.query('SELECT is_active FROM products WHERE id=37'),[(0,)])
        self.assertEqual(self.query('SELECT upstream_stock FROM sku_mappings WHERE id=9'),[(0,)])

    def test_missing_current_twice_then_switch(self):
        del self.items[92]
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'missing_confirmation')
        self.assertEqual(self.route(),(92,92))
        self.cycle()
        self.assertEqual(self.route(),(57,57))

    def test_checkout_built_before_switch_retries_with_current_instructions(self):
        old = self.query('SELECT instructions_json FROM products WHERE id=37')[0][0]
        self.cycle()
        with self.assertRaisesRegex(sqlite3.IntegrityError,'Refresh checkout'), self.db:
            self.db.execute("INSERT INTO orders(id,status) VALUES(2,'pending_payment')")
            self.db.execute("INSERT INTO order_items(order_id,product_id,instructions_json) VALUES(2,37,?)",(old,))
        self.assertEqual(self.query('SELECT id FROM orders WHERE id=2'),[])
        new = self.query('SELECT instructions_json FROM products WHERE id=37')[0][0]
        with self.db:
            self.db.execute("INSERT INTO orders(id,status) VALUES(2,'pending_payment')")
            # Equivalent JSON serialized by a different encoder is accepted.
            self.db.execute("INSERT INTO order_items(order_id,product_id,instructions_json) VALUES(2,37,?)",
                            (json.dumps(json.loads(new),ensure_ascii=True).encode(),))
            self.db.execute("INSERT INTO order_items(order_id,product_id,instructions_json) VALUES(2,45,?)",(old,))
        self.assertEqual(self.query('SELECT product_id FROM order_items WHERE order_id=2 ORDER BY id'),[(37,),(45,)])

    def test_deleted_draft_stays_deleted_and_discovery_does_not_duplicate(self):
        self.listing(96,62,57,False)
        for table,id_ in (('products',96),('product_skus',96),('product_mappings',62),('sku_mappings',62)):
            self.db.execute('UPDATE '+table+" SET deleted_at='operator' WHERE id=?",(id_,))
        self.cycle()
        self.cycle()
        self.assertEqual(self.route(),(57,57))
        self.assertEqual(self.query('SELECT count(*) FROM products WHERE deleted_at IS NULL'),[(3,)])
        self.assertEqual(self.query('SELECT deleted_at FROM products WHERE id=96'),[('operator',)])

    def test_manual_cover_requires_review_and_freeze_keeps_stock_current(self):
        self.db.execute("""UPDATE products SET images='["custom.svg"]' WHERE id=37""")
        self.assertEqual(self.cycle()['regional_selections'][0]['reason'],'presentation_review')
        self.assertEqual(self.route(),(92,92))
        self.items[92]['cost']='607'
        self.assertEqual(self.cycle(freeze=True)['regional_selections'][0]['reason'],'selection_frozen')
        self.assertEqual(self.query('SELECT cost_price_amount FROM products WHERE id=37'),[(607,)])

    def test_dry_run_and_failure_after_switch_are_atomic(self):
        self.assertEqual(self.cycle(apply=False)['regional_selections'][0]['reason'],'switched')
        self.assertEqual(self.route(),(92,92))
        with patch.object(sync,'event',side_effect=RuntimeError('late failure')):
            with self.assertRaises(RuntimeError):self.cycle()
        self.assertEqual(self.route(),(92,92))
        self.assertEqual(self.query("SELECT count(*) FROM sqlite_master WHERE name='ellaix_regional_items'"),[(0,)])
        self.cycle()
        with self.assertRaisesRegex(ValueError,'Previously enabled regional rules missing'):
            self.cycle(groups=[])


class ProtocolTests(unittest.TestCase):
    def test_pricing(self):
        self.assertEqual(sync.new_price('100'),'122.00'); self.assertEqual(sync.new_price('3.01'),'3.68')
        for value in ('NaN','Infinity','0','-1','1.001'):
            with self.subTest(value=value), self.assertRaises((ValueError,ArithmeticError)): sync.new_price(value)

    def test_no_purchase_or_arbitrary_host_endpoint(self):
        client=object.__new__(sync.Supplier)
        for endpoint in ('/shared/trade','/shared/commodity/query','https://evil.invalid'):
            with self.subTest(endpoint=endpoint), self.assertRaises(ValueError): client.post(endpoint)

    def test_fetch_complete_and_identity(self):
        class Fake:
            def post(self,path,extra=None):
                if path.endswith('/items'): return [{'id':10,'name':'SMS','children':[{'id':108,'code':'a'}]}]
                if path.endswith('/item'): return {'id':108,'code':'a','name':'SMS','status':1,'delivery_way':0,'minimum':1,'maximum':1}
                if path.endswith('/valuation'): return {'price':'3','currency_code':'USD'}
                return {'stock':'5'}
        fetched=sync.fetch(Fake())['items'][108]
        self.assertEqual((fetched['stock'],fetched['cost'],fetched['quote_currency']),(5,'3.00','USD'))
        class Bad(Fake):
            def post(self,path,extra=None):
                v=super().post(path,extra)
                if path.endswith('/item'): v['id']=999
                return v
        result=sync.fetch(Bad()); self.assertEqual(result['items'],{}); self.assertEqual(len(result['failures']),1)

    def test_directory_drift_rejected(self):
        class Fake:
            n=0
            def post(self,path,extra=None):
                self.n+=1
                return [] if self.n==1 else [{'id':1,'children':[{'id':2,'code':'x'}]}]
        with self.assertRaises(ValueError): sync.fetch(Fake())


if __name__ == '__main__': unittest.main()
