import { Problem } from './security.mjs'
import { redemptionDomain } from './delivery-source.mjs'
import { customerDelivery } from './delivery.mjs'

const stockReference = (hash) => 'stock:' + hash
const validID = (value) => Number.isSafeInteger(value) && value > 0
const invalid = () => new Problem('STOCK_CONFLICT', '库存映射已变化，请重新核验。', 409)
const safeCode = /^[A-Za-z0-9_-]{8,128}$/

// The reviewed catalog distinguishes opening cards, attach/renewal cards and regions.
// Only exact structured variants identify a SKU. In particular plain "Pro" is ambiguous.
const variants = new Map([
  ['go/EG/open', 'QZWEB-4'],
  ['plus/PH/open', 'QZWEB-5'],
  ['pro5x/PH/open', 'QZWEB-6'],
  ['pro20x/PH/open', 'QZWEB-55'],
  ['pro20x/PH/renew', 'QZWEB-7'],
  ['pro50x/PH/open', 'QZWEB-56'],
  ['pro5x/SE/open', 'SE-PRO100-251'],
  ['pro50x/CL/open', 'QZWEB-58'],
])
const countries = { PH: '菲律宾', EG: '埃及', CL: '智利', SE: '瑞典', US: '美国' }
const names = {
  go: 'ChatGPT Go',
  plus: 'ChatGPT Plus',
  pro5x: 'ChatGPT Pro 100 美金',
  pro20x: 'ChatGPT Pro 200 美金',
  pro50x: 'ChatGPT Pro 500 美金',
}
const clean = (text) => (typeof text === 'string' ? text.toLowerCase().trim().replace(/[ _-]/g, '') : '')

const openingFlows = new Set([
  'direct',
  'open',
  'opening',
  'checkout',
  'directcharge',
  'directpayment',
  'subscription',
])
const renewalFlows = new Set(['cardattach', 'renew'])
const variantName = (country, mode) => countries[country] + ' · ' + (mode === 'renew' ? '续费绑卡' : '直接开通')
// The reviewed SKUs restrict the product family. Only mock mode uses the fixture regions.
export const stockCatalog = [...variants].map(([variant, sku_code]) => {
  const [key, country, mode] = variant.split('/')
  return {
    key,
    country,
    mode,
    sku_code,
    plan: names[key],
    variant: variantName(country, mode),
  }
})
const regions = new Map(Object.entries(countries).map(([code, name]) => [name, code]))
regions.set('菲区', 'PH')
regions.set('美区', 'US')

// Public titles change with the supplier while the SKU and even the URL can stay the same.
// Never infer the region from a slug or allow a newly listed, unrelated product by name alone.
export async function listedStockCatalog(fetchImpl = fetch) {
  const result = []
  const seen = new Set()
  const signal = AbortSignal.timeout(5000)
  try {
    let pages = 1
    for (let page = 1; page <= pages; page++) {
      const response = await fetchImpl('http://127.0.0.1:8080/api/v1/public/products?page=' + page + '&page_size=100', {
        headers: { Accept: 'application/json', 'X-Lang': 'zh-CN' }, redirect: 'error', cache: 'no-store', signal,
      })
      if (!response.ok) throw new Error()
      const { status_code, data, pagination } = await response.json()
      pages = pagination?.total_page
      if (status_code !== 0 || !Array.isArray(data) || !Number.isSafeInteger(pages) || pages < 0 || pages > 100)
        throw new Error()
      for (const p of data) {
        if (p.fulfillment_type !== 'auto' || p.is_active === false || !validID(p.id)) continue
        const active = p.skus?.filter(s => s.is_active === true) || []
        if (active.length !== 1 || !validID(active[0].id)) continue
        const sku = active[0]
        const rule = stockCatalog.find(row => row.sku_code === sku.sku_code)
        if (!rule) continue
        if (seen.has(sku.sku_code)) throw new Error()
        seen.add(sku.sku_code)
        const title = p.title?.['zh-CN']?.replace(/\s/g, '') || ''
        const parts = /^ChatGPT(.+?)(兑换码|续费绑卡)[｜|]([^｜|]+)[｜|]自动发码$/.exec(title)
        const country = parts && regions.get(parts[3])
        if (!country || planKey(parts[1]) !== rule.key || (parts[2] === '续费绑卡') !== (rule.mode === 'renew')) continue
        result.push({ ...rule, country, variant: variantName(country, rule.mode), product_id: p.id, sku_id: sku.id })
      }
    }
    return result
  } catch {
    throw new Problem('STOCK_CATALOG_UNAVAILABLE', '无法读取商城在售规格，请稍后重新核验。', 503)
  }
}

function selectedRow(catalog, input) {
  return catalog.find(row => row.sku_code === input.sku_code &&
    (row.product_id === undefined || (row.product_id === input.product_id && row.sku_id === input.sku_id)))
}

function planKey(value) {
  const key = clean(value).replace(/^chatgpt/, '')
  const amounts = { pro100美金: 'pro5x', pro200美金: 'pro20x', pro500美金: 'pro50x' }
  return Object.hasOwn(amounts, key) ? amounts[key] : key
}

function candidates(data, catalog) {
  const product = clean(data.product)
  const raw = planKey(data.plan)
  const renewal = raw.endsWith('renew')
  const key = renewal ? raw.slice(0, -5) : raw
  const country = String(data.payment_country || '')
    .trim()
    .toUpperCase()
  const flow = clean(data.plan_flow)
  if (
    (product && !['gpt', 'chatgpt'].includes(product)) ||
    (data.require_plus_promo != null && data.require_plus_promo !== false) ||
    (data.duration_months != null && data.duration_months !== 1) ||
    (flow && !openingFlows.has(flow) && !renewalFlows.has(flow)) ||
    (renewal && openingFlows.has(flow))
  )
    return []
  const mode = renewal || renewalFlows.has(flow) ? 'renew' : flow ? 'open' : ''
  return catalog.filter(
    (row) =>
      (!key || (key === 'pro' ? row.key.startsWith('pro') : row.key === key)) &&
      (!country || row.country === country) &&
      (!mode || row.mode === mode),
  )
}

export function matchLegacyStock(data = {}, catalog = stockCatalog) {
  if (!data || typeof data !== 'object') return null
  const raw = planKey(data.plan)
  if (
    !['gpt', 'chatgpt'].includes(clean(data.product)) ||
    !Object.hasOwn(names, raw.replace(/renew$/, '')) ||
    !data.payment_country
  )
    return null
  const matches = candidates(data, catalog)
  if (matches.length !== 1) return null
  const { sku_code, plan, variant } = matches[0]
  return { sku_code, plan, variant }
}

function blockedLegacyStatus(reply) {
  if (reply.used === true || reply.status === 'used') return { state: 'used' }
  if (['invalid', 'revoked', 'expired', 'disabled'].includes(reply.status)) return { state: 'invalid', reason: 'disabled' }
  if (reply.can_resubmit === false || ['queued', 'processing', 'redeeming'].includes(reply.status))
    return { state: 'review' }
  return null
}

function originalPreviewFacts(preview, source) {
  if (!preview || [preview.cdk_code, preview.code, preview.cdk].some(code => code != null && code !== source))
    return { state: 'review' }
  const blocked = blockedLegacyStatus(preview)
  if (blocked) return blocked
  const token = preview.redemption_token
  const key = planKey(preview.plan).replace(/renew$/, '')
  if (
    typeof token !== 'string' || !token.trim() || token.length > 2048 ||
    !['gpt', 'chatgpt'].includes(clean(preview.product)) || !Object.hasOwn(names, key) ||
    (preview.status != null && preview.status !== 'unused') ||
    (preview.used != null && preview.used !== false) ||
    (preview.can_resubmit != null && preview.can_resubmit !== true) ||
    preview.valid === false || preview.available === false
  ) return { state: 'review' }
  const country = clean(preview.payment_country)
  const region = clean(preview.region)
  if (country && region && country !== region) return { state: 'review' }
  // Keep only non-secret product metadata. The preview credential has no role in stock issuance.
  const { product, plan, plan_flow, duration_months, require_plus_promo } = preview
  const payment_country = preview.payment_country || preview.region
  return { facts: { product, plan, plan_flow, duration_months, require_plus_promo, payment_country }, plan: names[key] }
}

// Use the operator's last explicit decision as a time-limited grant. Reading
// it cannot extend the deadline. Inventory never enters the checkout state.
export function verificationWindow(store, cardID) {
  const event = store.get(
    "SELECT id,action,at FROM audit WHERE subject=? AND action IN ('stock_verify_on','stock_verify_off') ORDER BY id DESC LIMIT 1",
    cardID,
  )
  const server_time = Date.now()
  const expires = event?.action === 'stock_verify_on' ? event.at + 600000 : 0
  const enabled = expires > server_time && event.at <= server_time
  return { enabled, expires_at: enabled ? expires : 0, server_time, revision: String(event?.id ?? 0) }
}

async function readStockPreview(service, card) {
  const provider = service.routing.require(card)
  const source = service.vault.decrypt(card.source_enc)
  let facts
  if (provider === 'legacy') {
    const device = 'stock-' + service.vault.hash('source', source).slice(0, 40)
    const preview = await service.partner.call('preview', {code:source}, device, {timeout:7000})
    const check = originalPreviewFacts(preview, source)
    if (check.state) return {result:check.state}
    facts = check.facts
  } else {
    // A Wudi partner preview would create an order. Only query its card status.
    const status = await service.links.partner.cardStatus(source, {includeStockPlan:true})
    if (status?.scope !== 'card' || status.source !== 'wudi_main') return {result:'review'}
    if (status.status === 'used' || status.used === true) return {result:'used'}
    if (status.status === 'disabled') return {result:'invalid'}
    if (status.status !== 'unused' || status.used !== false ||
        (status.redemption_status && !['cancelled','expired'].includes(status.redemption_status)))
      return {result:'review'}
    facts = status.stock_plan || {}
  }
  const key = planKey(facts.plan).replace(/renew$/, '')
  const region = typeof facts.payment_country === 'string' ? facts.payment_country.trim().toUpperCase() : ''
  return {result:'verified', plan:Object.hasOwn(names,key) ? key : null,
    country:Object.hasOwn(countries,region) ? region : null}
}

export async function testInventoryCard(service, card, limit) {
  const pending = () => new Problem('STOCK_PENDING','库存卡密待订单交付。',409)
  const {store} = service
  const window = verificationWindow(store, card.id)
  if (!window.enabled || !card.reference.startsWith('stock:') || card.status !== 'inventory' ||
      card.order_id || card.attempt_id || card.revoked_at) throw pending()
  limit('stock-test:'+card.id,6)
  let preview
  try {
    preview = await readStockPreview(service, card)
  } catch (err) {
    preview = {result:err?.code==='UPSTREAM_NOT_FOUND' ? 'missing' : 'unavailable'}
  }
  const current = store.get('SELECT status,order_id,attempt_id,revoked_at,source_provider FROM cards WHERE id=?',card.id)
  const latest = verificationWindow(store, card.id)
  if (!latest.enabled || latest.revision !== window.revision || current?.status !== 'inventory' ||
      current.order_id || current.attempt_id || current.revoked_at || current.source_provider !== card.source_provider)
    throw new Problem('STOCK_CHECK_ENDED','测试已结束或库存状态已更新，请重新验证。',409)
  store.audit('stock_test_'+preview.result,card.id,'stock-verifier')
  return {state:'stock_test', ...preview, can_check:false, submitted:false}
}

async function verifyOriginalStock(partner, source, device, catalog) {
  const request = op => partner.call(op, { code: source }, device, { timeout: 7000 })
  let record
  try {
    record = await request('lookup')
  } catch (error) {
    // A newly issued code can pass the recharge page's first step before it has any lookup history.
    if (error?.code !== 'UPSTREAM_NOT_FOUND') throw error
    const preview = await request('preview')
    return originalPreviewFacts(preview, source)
  }
  if (record?.cdk_code !== source) return { state: 'review' }
  const blocked = blockedLegacyStatus(record)
  if (blocked) return blocked
  if (record.status !== 'unused' || record.used !== false || record.can_resubmit !== true)
    return { state: 'review' }
  if (matchLegacyStock(record, catalog)) return { facts: record }

  const details = await request('preview')
  if (!details || (details.cdk_code != null && details.cdk_code !== source)) return { state: 'review' }
  const blockedPreview = blockedLegacyStatus(details)
  if (blockedPreview) return blockedPreview
  if (
    (record.plan && details.plan && planKey(record.plan) !== planKey(details.plan)) ||
    ['product', 'payment_country', 'plan_flow', 'require_plus_promo', 'duration_months'].some(
      k => record[k] != null && details[k] != null && String(record[k]).toLowerCase() !== String(details[k]).toLowerCase(),
    )
  ) return { state: 'review' }
  const facts = { ...record }
  for (const [key, value] of Object.entries(details))
    if (value != null && value !== '') facts[key] = value
  return { facts }
}

export async function checkStock(service, input, actor, catalog = stockCatalog) {
  const { source_code: source, provider, sku_code: selected } = input
  const manualTarget = selected !== undefined || input.product_id !== undefined || input.sku_id !== undefined
  if (
    typeof source !== 'string' ||
    !safeCode.test(source) ||
    /^PAIPLUS-/i.test(source) ||
    !['legacy', 'wudi'].includes(provider) ||
    (manualTarget &&
      (!selectedRow(catalog, input) || !validID(input.product_id) || !validID(input.sku_id)))
  ) {
    return { state: 'invalid' }
  }
  const hash = service.vault.hash('source', source)
  const existing = service.store.get('SELECT * FROM cards WHERE source_hash=?', hash)
  if (
    existing &&
    (existing.reference !== stockReference(hash) ||
      existing.order_id ||
      existing.status !== 'inventory' ||
      (existing.source_provider && existing.source_provider !== provider) ||
      (manualTarget && (existing.product_id !== input.product_id || existing.sku_id !== input.sku_id)))
  )
    return { state: 'duplicate' }
  try {
    let facts, verifiedPlan
    if (provider === 'wudi') {
      if (!service.links?.partner?.cardStatus) return { state: 'unavailable' }
      const result = await service.links.partner.cardStatus(source, { includeStockPlan: true })
      if (result.scope !== 'card') return { state: 'review' }
      if (result.status === 'used') return { state: 'used' }
      if (result.status === 'disabled') return { state: 'invalid', reason: 'disabled' }
      if (
        result.source !== 'wudi_main' ||
        result.status !== 'unused' ||
        result.used !== false ||
        (result.redemption_status && !['cancelled', 'expired'].includes(result.redemption_status))
      )
        return { state: 'review' }
      facts = result.stock_plan || {}
      if (
        selected &&
        result.stock_plan_name &&
        !candidates({ ...facts, plan: result.stock_plan_name }, catalog).some((row) => row.sku_code === selected)
      )
        return { state: 'mismatch' }
    } else {
      if (!service.partner) return { state: 'unavailable' }
      const device = 'stock-' + hash.slice(0, 40)
      const result = await verifyOriginalStock(service.partner, source, device, catalog)
      if (result.state) return result
      facts = result.facts
      verifiedPlan = result.plan
    }
    const match = matchLegacyStock(facts, catalog)
    if (manualTarget && !candidates(facts, catalog).some((row) => row.sku_code === selected)) {
      return { state: 'mismatch', plan: match?.plan ?? verifiedPlan, variant: match?.variant }
    }
    const sku = manualTarget ? selected : match?.sku_code
    if (!sku) return { state: 'review' }
    const row = catalog.find(candidate => candidate.sku_code === sku)
    const manualPlan = !match
    const ticket = service.vault.encrypt(
      JSON.stringify({
        purpose: 'stock',
        actor,
        source,
        provider,
        sku,
        country: row.country,
        manualPlan,
        ...(manualTarget || row.product_id ? { product_id: row.product_id ?? input.product_id, sku_id: row.sku_id ?? input.sku_id } : {}),
        expires: Date.now() + 300000,
      }),
    )
    return { state: 'ready', ...match, plan: match?.plan ?? verifiedPlan, sku_code: sku, manual_plan: manualPlan, ticket, card_id: existing?.id }
  } catch (err) {
    return err?.code === 'UPSTREAM_NOT_FOUND'
      ? { state: 'invalid', reason: 'not_found' }
      : { state: 'unavailable' }
  }
}

export function issueStock(service, input, actor, catalog = stockCatalog) {
  let proof
  try {
    proof = JSON.parse(service.vault.decrypt(input.ticket))
  } catch {
    throw invalid()
  }
  const current = selectedRow(catalog, input)
  if (
    !current || proof?.country !== current.country ||
    proof?.purpose !== 'stock' ||
    proof.actor !== actor ||
    !(proof.expires > Date.now()) ||
    proof.sku !== input.sku_code ||
    (proof.product_id !== undefined &&
      (proof.product_id !== input.product_id || proof.sku_id !== input.sku_id)) ||
    !validID(input.product_id) ||
    !validID(input.sku_id)
  )
    throw invalid()
  const ref = stockReference(service.vault.hash('source', proof.source))
  return service.store.transaction(() => {
    const old = service.store.get('SELECT * FROM cards WHERE reference=?', ref)
    if (
      old &&
      (old.product_id !== input.product_id ||
        old.sku_id !== input.sku_id ||
        (old.source_provider && old.source_provider !== proof.provider) ||
        old.order_id ||
        old.status !== 'inventory')
    )
      throw invalid()
    const row = service._issue(ref, proof.source, String(input.label || '').slice(0, 120), proof.provider)
    if (!old) {
      service.store.run(
        "UPDATE cards SET product_id=?,sku_id=?,source_provider=?,status='inventory',updated_at=? WHERE id=?",
        input.product_id,
        input.sku_id,
        proof.provider,
        Date.now(),
        row.id,
      )
      service.store.audit(proof.manualPlan ? 'stock_import_manual_plan' : 'stock_import', row.id, actor)
    }
    return {
      card_id: row.id,
      masked: 'PAIPLUS-••••••••••-••••••' + row.code.slice(-4),
      sku_code: proof.sku,
      source_site: redemptionDomain(proof.provider),
    }
  })
}

export function deliverStock(service, { card_ids: ids, product_id, sku_id, order_id, order_no }) {
  if (
    !Array.isArray(ids) ||
    !ids.length ||
    ids.length > 100 ||
    new Set(ids).size !== ids.length ||
    !ids.every((x) => typeof x === 'string' && /^[\w-]{16,80}$/.test(x)) ||
    ![product_id, sku_id, order_id].every(validID) ||
    typeof order_no !== 'string' ||
    !order_no ||
    order_no.length > 100
  )
    throw invalid()
  return service.store.transaction(() => {
    const previous = service.store.all(
      "SELECT id FROM cards WHERE reference LIKE 'stock:%' AND order_id=?",
      order_id,
    )
    if (previous.length && (previous.length !== ids.length || previous.some((row) => !ids.includes(row.id))))
      throw invalid()
    const cards = ids.map((id) => {
      const row = service.store.get('SELECT * FROM cards WHERE id=?', id)
      if (
        !row ||
        !row.reference.startsWith('stock:') ||
        !redemptionDomain(row.source_provider) ||
        row.product_id !== product_id ||
        row.sku_id !== sku_id
      )
        throw invalid()
      // The card retains its own site, even in a mixed batch. Never guess or reroute on delivery.
      service.routing.require(row)
      if (row.order_id) {
        if (row.order_id !== order_id || row.order_no !== order_no) throw invalid()
      } else {
        if (row.status !== 'inventory' || row.attempt_id || row.revoked_at || service.trials?.blocks(id)) throw invalid()
        service.store.run(
          "UPDATE cards SET status='ready',order_id=?,order_no=?,updated_at=? WHERE id=?",
          order_id,
          order_no,
          Date.now(),
          id,
        )
        service.store.audit('stock_delivered', id)
      }
      return { code: service.vault.decrypt(row.code_enc) }
    })
    return customerDelivery(cards, service.publicOrigin)
  })
}
