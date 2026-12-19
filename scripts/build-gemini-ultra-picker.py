"""Reproduce the Ultra storefront change against the exact published Vue assets.

An older checkout lacks the deployed Pro picker. Start with the verified live
modules to preserve the current checkout, discounts, SEO and other features.
Only the picker, card and display price helper receive code. Re-version their transitive JS importers to
avoid mutating cached asset URLs or loading multiple copies of the Vue app.
"""
import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

DETAIL = "assets/ProductDetail-D7DFv_oF.js"
STORE = "assets/Storefront-doOXNjIt.js"
PRICING = "assets/storefront-5JDapwHa.js"
MAIN = "assets/index-Oda2-DMc.js"
ENTRIES = ("index.html", "storefront-entry.js")
PINS = {
    PRICING: "452a6f45ff918f95143751a564f2a0693d56a09db6de58de38ceff9ff79eda85",
    MAIN: "a1408f96b7ecacf423c3dcaf5b80b053eade9741f4b8668e8b2f0b0830866d31",
    DETAIL: "a891e38c8ef20819c41f5e37dcd25b71b87eda2443dc297fdb9d59ee12b11e04",
    STORE: "b20d28680464a157d965c541c2f53094d9710e7a74adf3efa15433b7aa0abca0",
    ENTRIES[0]: "c1eec9cff7d1416ec488b8876f1e581c10797f599585e452e34ca9b2d2234c49",
    ENTRIES[1]: "2057293ecf374d53de20f157c83ba2587f85aede82de3db81a79c2a48d786bf4",
}
MODULE = re.compile(r'''(?P<prefix>\./|/?assets/)(?P<name>[\w.-]+\.js)(?=["'?#\x60])''')


def sha(blob):
    return hashlib.sha256(blob).hexdigest()


def once(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f"Expected one occurrence of {old}")
    return text.replace(old, new)


def pricing_source():
    # Use the same implementation as the typed storefront and its tests.
    source = Path(__file__).resolve().parents[1]/"frontend/user/src/utils/storefrontPricing.ts"
    code = subprocess.check_output([
        "node", "--no-warnings", "-e",
        "const ts=require('node:fs').readFileSync(process.argv[1],'utf8');"
        "process.stdout.write(require('node:module').stripTypeScriptTypes(ts))", str(source)
    ]).decode("utf-8")
    # Git can check the TypeScript out as CRLF. Keep the asset hashes stable.
    return code.replace("\r\n", "\n").replace("export function ", "function ").strip()


def build(base, output, pricing_js=None):
    output.mkdir(parents=True, exist_ok=True)
    if any(output.iterdir()):
        raise ValueError("Use an empty output directory")
    src = {p.relative_to(base).as_posix():p.read_bytes() for p in (base/"assets").glob("*.js")}
    src.update({p:(base/p).read_bytes() for p in ENTRIES})
    if any(sha(src[k]) != v for k,v in PINS.items()):
        raise ValueError("Published assets have changed. Review the new Pro component.")
    helper = (Path(__file__).resolve().parents[1]/"docs/catalog/gemini-ultra-account/picker.mjs").read_text("utf-8")
    get_choices = once(helper, "export function", "function")
    # Preserve all existing fallback branches and the original Pro resolver.
    header = "function jt(n,r,_,f){"
    detail = once(src[DETAIL].decode(), header,
        get_choices + "\n" + header + 'if(n?.slug==="gemini-ultra-account")return geminiUltraChoices(n,r,_,f,St);')
    # Manual capacity is unlimited. Communicate the actual wait before checkout.
    # Removing the 预订 tag restores the normal stock label, including on mobile.
    predicate = 'p=>p?.slug==="gemini-ultra-account"&&p.fulfillment_type==="manual"&&p.stock_status==="unlimited"&&p.tags?.includes("预订")'
    detail = once(detail, "e(I)(e(l))",
                  f'e(_)==="zh-CN"&&({predicate})(e(l))?"补货后发货":e(I)(e(l))')
    # The longer name otherwise leaves a lone 号 on the second line. Flag 5
    # asks Vue to update both text and style when navigating between products.
    detail = once(detail, 't("h1",ws,o(e(f)(e(l).title)),1)',
        't("h1",{...ws,style:T.value&&e(l).slug==="gemini-ultra-account"?'
        '{wordBreak:"keep-all",textWrap:"balance",fontSize:tt.value?"clamp(21px,2vw,26px)":""}:null},'
        'o(e(f)(e(l).title)),5)')
    branch = 'Ae=a=>{if(!ke(a))return o("shopUi.outOfStock");'
    store = once(src[STORE].decode(), branch,
                 branch + f'if(u.locale==="zh-CN"&&({predicate})(a))return "可预订";')
    store = once(store, "minimumFractionDigits:0,maximumFractionDigits:2",
                 "minimumFractionDigits:a.skus?.length>1&&!Number.isInteger(n)?2:0,maximumFractionDigits:2")
    # Preserve the published module exports and the existing stable sorter.
    pricing = src[PRICING].decode()
    start, end = pricing.index("const s=t=>"), pricing.index('function f(t,n="asc")')
    pricing = pricing[:start] + "\n" + (pricing_js or pricing_source()) + "\nconst u=storefrontPrice;\n" + pricing[end:]
    edits = {DETAIL:detail, STORE:store, PRICING:pricing}
    text = {n:edits.get(n,b.decode()) for n,b in src.items()}
    refs = {n:{"assets/"+m["name"] for m in MODULE.finditer(s)} for n,s in text.items()}
    missing = {p for names in refs.values() for p in names if p not in src}
    if missing:
        raise ValueError(f"Incomplete published graph: {missing}")
    changed = set(edits)
    while True:
        more = {k for k,targets in refs.items() if targets & changed} - changed
        if not more:
            break
        changed.update(more)
    if not {MAIN,*ENTRIES}.issubset(changed):
        raise ValueError("Entry points do not reach the new picker")
    version = sha(b''.join(text[n].encode() for n in sorted(changed)))[:12]
    renamed = {n:n[:-3]+"-u"+version+".js" for n in changed if n not in ENTRIES}
    def update(match):
        key = "assets/"+match["name"]
        return match["prefix"] + Path(renamed.get(key,key)).name
    manifest = {"version":version, "base":{n:sha(b) for n,b in src.items()}, "files":{},
                "logic":list(edits), "renamed":renamed}
    for name in sorted(changed):
        payload = MODULE.sub(update,text[name])
        if any("assets/"+m["name"] in changed for m in MODULE.finditer(payload)):
            raise ValueError("Stale module reference: "+name)
        dest = renamed.get(name,name)
        target = output/dest
        target.parent.mkdir(parents=True,exist_ok=True)
        target.write_bytes(payload.encode())
        manifest["files"][dest]=sha(target.read_bytes())
    return manifest


if __name__=="__main__":
    args=argparse.ArgumentParser(description=__doc__)
    args.add_argument("baseline",type=Path)
    args.add_argument("output",type=Path)
    options=args.parse_args()
    manifest=build(options.baseline,options.output)
    options.output.with_suffix(".json").write_text(json.dumps(manifest,indent=2,sort_keys=True),"utf-8")
    print(manifest["version"],len(manifest["files"]))
