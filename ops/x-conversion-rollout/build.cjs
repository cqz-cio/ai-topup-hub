// Build the additive files for the existing split-storefront deployment.
// The regular Vue build imports the components directly. This adapter avoids
// replacing unrelated, independently released admin screens or the storefront.
const fs = require('node:fs')
const path = require('node:path')
const crypto = require('node:crypto')
const assert = require('node:assert/strict')
const root = path.resolve(__dirname, '../..')
const ts = require(require.resolve('typescript', { paths: [path.join(root, 'frontend/admin')] }))
const [admin, user, traffic, out] = process.argv.slice(2)
const text = p => fs.readFileSync(p, 'utf8')
const digest = b => crypto.createHash('sha256').update(b).digest('hex')
const pins = {}
const files = {}
function emit(name, content) {
  const target = path.resolve(out, name)
  fs.mkdirSync(path.dirname(target), { recursive: true })
  fs.writeFileSync(target, content)
  files[name] = digest(content)
}
function asset(dir, prefix, content, extension = 'js') {
  const name = '/assets/' + prefix + '-' + digest(content).slice(0, 16) + '.' + extension
  emit(dir + name, content)
  return name
}
function one(source, find, change) {
  assert.equal(source.split(find).length, 2, 'missing/ambiguous ' + find)
  return source.replace(find, () => change)
}
function compile(filename) {
  const result = ts.transpileModule(text(path.join(root, filename)), {
    compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.ESNext, removeComments: true },
    reportDiagnostics: true, fileName: filename,
  })
  assert.equal(result.diagnostics.length, 0)
  assert.doesNotMatch(result.outputText, /^\s*import\s/m)
  return result.outputText
}
function pinned(name, p, expected) {
  const data = text(p)
  assert.equal(digest(data), expected, 'review a changed ' + name + ' before building')
  pins[name] = expected
  return data
}
const chunk = '/assets/ChannelReport-cc67b833914caea5.js'
let host = pinned('admin' + chunk, traffic, 'cc67b833914caea5ace79d4406caea0483ecd0cf27bf470f41701983cae99e22')
let html = pinned('admin/index.html', admin, '1546670bb838373cabca6f3f0e9dcce43d747c627972c337071263ae6195fb72')
let loader = pinned('user/storefront-entry.js', user, 'ab04297462de17a593476a479c331649dc53836f4e05b59046854fa73e999d77')
const api = asset('admin', 'XConversions', compile('frontend/admin/src/utils/xConversions.ts'))
const css = asset('admin', 'XConversions', text(path.join(root, 'frontend/admin/src/styles/xConversions.css')), 'css')
const entry = asset('user', 'XRegistration', compile('frontend/user/src/utils/xChannel.ts') + '\nobserveXRegistration();\n')
// Use the embedded channel app's own VNode factory, not a second Vue instance.
assert(host.includes('Te=wc;function wc(') && host.includes('function Gn(e,t){') && host.includes('Yd={getChannelTraffic:e=>Xa.get('))
host = 'import{createXReport as createXPanel}from' + JSON.stringify(api) + ';' + host
host = one(host, 'const{t}=Xn()', 'const{t,locale:xLocale}=Xn(),xRev=ye(0),xPanel=createXPanel(Gn,Te,params=>Xa.get("/admin/dashboard/overview",{params}))')
host = one(host, 'async function te(){const d=++se;', 'async function te(){const d=++se;xRev.value=d;')
const mark = 'C.value?(Y(),Q("div",Lh,'
host = one(host, mark, 'Te(xPanel,{fromDay:T.value.from,toDay:T.value.to,revision:xRev.value,locale:xLocale.value},null,8,["fromDay","toDay","revision","locale"]),' + mark)
const next = asset('admin', 'ChannelReport-x', host)
assert(!html.includes(chunk))
html = one(html, '{"imports":{', '{"imports":{' + JSON.stringify(chunk) + ':' + JSON.stringify(next) + ',')
html = one(html, '</head>', '<link rel="stylesheet" href="' + css + '">\n  </head>')
emit('admin/index.html', html)
const begin = 'void import("/assets/ChannelStart-'
loader = one(loader, begin, 'if(location.pathname==="/auth/register"&&location.hash==="#x")void import(' + JSON.stringify(entry) + ').catch(()=>{});' + begin)
emit('user/storefront-entry.js', loader)
fs.writeFileSync(path.join(out, '../manifest.json'), JSON.stringify({ before: pins, files }, null, 2))
console.log('Pinned inputs:', Object.keys(pins).length, 'outputs:', Object.keys(files).length)
