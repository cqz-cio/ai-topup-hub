"""Add one manual Gemini listing and four SKUs. Default to an in-memory trial."""
import argparse
import hashlib
import json
import sqlite3
from contextlib import closing
from datetime import datetime, timezone
from decimal import Decimal
from pathlib import Path


def check(condition, message):
    if not condition:
        raise ValueError(message)


def encode(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()


def read_catalog(directory):
    product = json.loads((directory / "product.json").read_text("utf-8"))
    product["content"] = (directory / "content.html").read_text("utf-8").strip()
    return product


def insert(db, table, fields):
    sql = f"INSERT INTO {table} ({','.join(fields)}) VALUES ({','.join('?' for key in fields)})"
    return db.execute(sql, tuple(fields.values())).lastrowid


def audit(db, exclude=None):
    """Hash the original rows inside the write transaction. Do not export their data."""
    result = {}
    for (name,) in db.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"):
        table = '"' + name.replace('"', '""') + '"'
        ids = (exclude or {}).get(name, [])
        where = f" WHERE id NOT IN ({','.join('?' for _ in ids)})" if ids else ""
        digest = hashlib.sha256()
        for row in db.execute(f"SELECT * FROM {table}{where} ORDER BY rowid", ids):
            digest.update(repr(tuple(row)).encode())
        result[name] = digest.digest()
    return result


def check_template(db, product, preview):
    category = db.execute("SELECT slug,name_json FROM categories WHERE id=11 AND is_active=1 AND deleted_at IS NULL").fetchone()
    check(category and json.loads(category[1])["zh-CN"] == "Gemini", "Gemini category changed")
    pro = db.execute("""SELECT id,category_id,images,purchase_type,min_purchase_quantity,
        max_purchase_quantity,stock_display_mode,fulfillment_type,manual_stock_total,
        payment_channel_ids,is_affiliate_enabled,is_mapped,is_active FROM products
        WHERE slug='gemini-pro-account' AND deleted_at IS NULL""").fetchone()
    if preview and not pro:
        # Older local catalogue has a different category slug and fewer payment methods.
        return [i for i in (5, 1, 2, 4) if db.execute(
            "SELECT 1 FROM payment_channels WHERE id=? AND is_active=1 AND deleted_at IS NULL", (i,)
        ).fetchone()]
    check(category[0] == "gemini" and pro and pro[:2] == (128, 11), "Missing reference product")
    check(json.loads(pro[2]) == [product["image"]] and pro[3:9] == ("guest", 1, 10, "status", "manual", -1)
          and pro[10:] == (0, 0, 1), "Pro template changed")
    check(db.execute("""SELECT count(*) FROM product_skus WHERE product_id=128 AND is_active=1
          AND manual_stock_total=-1 AND deleted_at IS NULL""").fetchone()[0] == 7, "Pro SKUs changed")
    return json.loads(pro[9])


def add(db, item, preview=False):
    slug = item["slug"]
    skus = item["skus"]
    check(slug == "gemini-ultra-account" and item["image"] == "/uploads/catalog/manual/gemini-logo-3c396c9e5020.webp",
          "Unexpected product")
    check([(s["code"],s["price"]) for s in skus] == [
        ("GEM-ULTRA-5X-FIRST","387.00"), ("GEM-ULTRA-5X-RT","508.00"),
        ("GEM-ULTRA-5X-WEB-FIRST","147.00"), ("GEM-ULTRA-20X-WEB-FIRST","259.00")
    ], "Unreviewed SKU or retail price")
    check(len({s["label"] for s in skus}) == 4 and "补货" in item["description"] and
          "录屏" in item["content"] and "heflower" not in item["content"].lower(), "Check product copy")
    channels = check_template(db, item, preview)
    check(channels, "No payment channels")
    existing = db.execute("""SELECT id, category_id, title_json, fulfillment_type, is_mapped, deleted_at
                             FROM products WHERE slug=?""", (slug,)).fetchone()
    if existing:
        check(existing[1] == 11 and json.loads(existing[2]) == {"zh-CN": item["title"]}
              and existing[3:] == ("manual", 0, None), "Conflicting slug")
        codes = [row[0] for row in db.execute("""SELECT sku_code FROM product_skus WHERE product_id=?
                  AND deleted_at IS NULL ORDER BY sort_order DESC, id""", (existing[0],))]
        check(codes == [s["code"] for s in skus], "Existing SKUs differ")
        return {"created": False, "product_id": existing[0]}
    check(not db.execute("""SELECT 1 FROM products WHERE lower(slug) LIKE '%gemini%ultra%'
          OR lower(cast(title_json AS text)) LIKE '%gemini%ultra%'""").fetchone(), "Possible duplicate Ultra")
    if db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='product_slug_aliases'").fetchone():
        check(not db.execute("SELECT 1 FROM product_slug_aliases WHERE slug=?", (slug,)).fetchone(), "Reserved alias")
    check(not db.execute("SELECT 1 FROM product_skus WHERE sku_code IN (?,?,?,?)",
                         [s["code"] for s in skus]).fetchone(), "SKU code in use")
    before = audit(db)
    fk = db.execute("PRAGMA foreign_key_check").fetchall()
    now = datetime.now(timezone.utc).isoformat()
    common = dict(manual_stock_total=-1, manual_stock_locked=0, manual_stock_sold=0, cost_price_amount=0,
                  is_active=1, created_at=now, updated_at=now)
    seo = {k: {"zh-CN": item[field]} for k, field in
           (("title","seo_title"),("description","description"),("keywords","keywords"))}
    # Storefront cards append “起”. Detail selects the first SKU by descending sort_order.
    pid = insert(db, "products", {
        **common, "category_id": 11, "slug": slug, "seo_meta_json": encode(seo),
        **{key + "_json": encode({"zh-CN": item[key]}) for key in ("title","description","content","instructions")},
        "price_amount": min((s["price"] for s in skus), key=Decimal),
        "wholesale_prices": encode([]), "tags": encode(item["tags"]), "images": encode([item["image"]]),
        "purchase_type":"guest", "min_purchase_quantity":1, "max_purchase_quantity":10,
        "stock_display_mode":"status", "fulfillment_type":"manual", "manual_form_schema_json":encode({}),
        "payment_channel_ids":json.dumps(channels,separators=(",",":")), "is_affiliate_enabled":0,
        "is_mapped":0, "sort_order":0,
    })
    ids = [insert(db, "product_skus", {
        **common, "product_id":pid, "sku_code":s["code"], "spec_values_json":encode({"规格":s["label"]}),
        "price_amount":s["price"], "sort_order":len(skus)-i,
    }) for i,s in enumerate(skus)]
    check(audit(db, {"products":[pid], "product_skus":ids}) == before, "Unexpected changes to existing data")
    check(db.execute("PRAGMA foreign_key_check").fetchall() == fk, "Foreign keys changed")
    rows = db.execute("""SELECT id,sku_code,price_amount,manual_stock_total,spec_values_json FROM product_skus
                         WHERE product_id=? AND is_active=1 ORDER BY sort_order DESC,id""", (pid,)).fetchall()
    check([(i,code,Decimal(str(price)),stock,json.loads(label)) for i,code,price,stock,label in rows] ==
          [(i,s["code"],Decimal(s["price"]),-1,{"规格":s["label"]}) for i,s in zip(ids,skus)], "SKU verification failed")
    if not preview:
        check(db.execute("SELECT first_listed_at FROM products WHERE id=?", (pid,)).fetchone()[0],
              "First listing was not recorded")
    return {"created":True, "product_id":pid, "sku_ids":ids, "tables_checked":len(before),
            "existing_rows_unchanged":True, "channels":channels}


def run(path, item, backup_dir=None, preview=False):
    uri = path.resolve(strict=True).as_uri()
    backup = None
    with closing(sqlite3.connect(uri + "?mode=ro", uri=True, timeout=8)) as source:
        if backup_dir is None:
            db = sqlite3.connect(":memory:")
            source.backup(db)
        else:
            target = backup_dir / datetime.now(timezone.utc).strftime("before-gemini-ultra-%Y%m%dT%H%M%S%fZ")
            target.mkdir(mode=0o700, parents=True)
            backup = target / "shop.db"
            with closing(sqlite3.connect(backup)) as dest:
                source.backup(dest, pages=512, sleep=0.05)
                check(dest.execute("PRAGMA quick_check").fetchone()[0] == "ok", "Backup integrity error")
            backup.chmod(0o600)
            db = sqlite3.connect(uri + "?mode=rw", uri=True, timeout=8)
    with closing(db):
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("BEGIN IMMEDIATE")
        try:
            report = add(db, item, preview)
            if backup:
                db.commit()
            else:
                db.rollback()
                if report["created"]:
                    check(not db.execute("SELECT 1 FROM products WHERE slug=?", (item["slug"],)).fetchone(),
                          "Trial did not roll back")
        except BaseException:
            db.rollback()
            raise
    return {**report, "applied":bool(backup), "backup":str(backup) if backup else None,
            "catalog_sha256":hashlib.sha256(encode(item)).hexdigest()}


if __name__ == "__main__":
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("--db", type=Path, required=True)
    args.add_argument("--preview", action="store_true", help="Allow the older local catalogue without Pro")
    args.add_argument("--apply", action="store_true")
    args.add_argument("--backup-dir", type=Path)
    options = args.parse_args()
    check(options.apply == bool(options.backup_dir), "Supply --apply and --backup-dir together")
    data = read_catalog(Path(__file__).resolve().parents[1] / "docs/catalog/gemini-ultra-account")
    print(json.dumps(run(options.db, data, options.backup_dir, options.preview), ensure_ascii=False, indent=2))
