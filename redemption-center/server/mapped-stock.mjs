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
  ['go/PH/open', 'QZWEB-4'],
  ['plus/PH/open', 'QZWEB-5'],
  ['pro5x/PH/open', 'QZWEB-6'],
  ['pro20x/PH/open', 'QZWEB-55'],
  ['pro20x/PH/renew', 'QZWEB-7'],
  ['pro50x/PH/open', 'QZWEB-56'],
  ['pro5x/EG/open', 'QZWEB-57'],
  ['pro50x/EG/open', 'QZWEB-58'],
])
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
const catalog = [...variants].map(([variant, sku_code]) => {
  const [key, country, mode] = variant.split('/')
  return {
    key,
    country,
    mode,
    sku_code,
    plan: names[key],
    variant: (country === 'PH' ? '菲律宾' : '埃及') + ' · ' + (mode === 'renew' ? '续费绑卡' : '直接开通'),
  }
})
export const stockSkuCodes = catalog.map((row) => row.sku_code)

function planKey(value) {
  const key = clean(value).replace(/^chatgpt/, '')
  const amounts = { pro100美金: 'pro5x', pro200美金: 'pro20x', pro500美金: 'pro50x' }
  return Object.hasOwn(amounts, key) ? amounts[key] : key
}

function candidates(data) {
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

export function matchLegacyStock(data = {}) {
  if (!data || typeof data !== 'object') return null
  const raw = planKey(data.plan)
  if (
    !['gpt', 'chatgpt'].includes(clean(data.product)) ||
    !Object.hasOwn(names, raw.replace(/renew$/, '')) ||
    !data.payment_country
  )
    return null
  const matches = candidates(data)
  if (matches.length !== 1) return null
  const { sku_code, plan, variant } = matches[0]
  return { sku_code, plan, variant }
}

function blockedLegacyStatus(reply) {
  if (reply.used === true || reply.status === 'used') return 'used'
  if (['invalid', 'revoked', 'expired', 'disabled'].includes(reply.status)) return 'invalid'
  if (reply.can_resubmit === false || ['queued', 'processing', 'redeeming'].includes(reply.status))
    return 'review'
  return null
}

export async function checkStock(service, input, actor) {
  const { source_code: source, provider, sku_code: selected } = input
  const manualTarget = selected !== undefined || input.product_id !== undefined || input.sku_id !== undefined
  if (
    typeof source !== 'string' ||
    !safeCode.test(source) ||
    /^PAIPLUS-/i.test(source) ||
    !['legacy', 'wudi'].includes(provider) ||
    (manualTarget &&
      (!stockSkuCodes.includes(selected) || !validID(input.product_id) || !validID(input.sku_id)))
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
    let facts
    if (provider === 'wudi') {
      if (!service.links?.partner?.cardStatus) return { state: 'unavailable' }
      const result = await service.links.partner.cardStatus(source, { includeStockPlan: true })
      if (result.scope !== 'card') return { state: 'review' }
      if (result.status === 'used') return { state: 'used' }
      if (result.status === 'disabled') return { state: 'invalid' }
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
        !candidates({ ...facts, plan: result.stock_plan_name }).some((row) => row.sku_code === selected)
      )
        return { state: 'mismatch' }
    } else {
      if (!service.partner) return { state: 'unavailable' }
      const device = 'stock-' + hash.slice(0, 40)
      const result = await service.partner.call('lookup', { code: source }, device, { timeout: 7000 })
      if (result?.cdk_code !== source) return { state: 'review' }
      const blocked = blockedLegacyStatus(result)
      if (blocked) return { state: blocked }
      if (result.status !== 'unused' || result.used !== false || result.can_resubmit !== true)
        return { state: 'review' }
      facts = result
      if (!matchLegacyStock(facts)) {
        const details = await service.partner.call('preview', { code: source }, device, { timeout: 7000 })
        if (!details || (details.cdk_code && details.cdk_code !== source)) return { state: 'review' }
        const blockedPreview = blockedLegacyStatus(details)
        if (blockedPreview) return { state: blockedPreview }
        if (
          (result.plan && details.plan && planKey(result.plan) !== planKey(details.plan)) ||
          ['product', 'payment_country', 'plan_flow', 'require_plus_promo', 'duration_months'].some(
            (k) =>
              result[k] != null &&
              details[k] != null &&
              String(result[k]).toLowerCase() !== String(details[k]).toLowerCase(),
          )
        )
          return { state: 'review' }
        facts = { ...result }
        for (const [key, value] of Object.entries(details))
          if (value != null && value !== '') facts[key] = value
      }
    }
    const match = matchLegacyStock(facts)
    if (manualTarget && !candidates(facts).some((row) => row.sku_code === selected)) {
      return { state: 'mismatch', plan: match?.plan, variant: match?.variant }
    }
    const sku = manualTarget ? selected : match?.sku_code
    if (!sku) return { state: 'review' }
    const manualPlan = !match
    const ticket = service.vault.encrypt(
      JSON.stringify({
        purpose: 'stock',
        actor,
        source,
        provider,
        sku,
        manualPlan,
        ...(manualTarget ? { product_id: input.product_id, sku_id: input.sku_id } : {}),
        expires: Date.now() + 300000,
      }),
    )
    return { state: 'ready', ...match, sku_code: sku, manual_plan: manualPlan, ticket, card_id: existing?.id }
  } catch (err) {
    return { state: err?.code === 'UPSTREAM_NOT_FOUND' ? 'invalid' : 'unavailable' }
  }
}

export function issueStock(service, input, actor) {
  let proof
  try {
    proof = JSON.parse(service.vault.decrypt(input.ticket))
  } catch {
    throw invalid()
  }
  if (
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
        row.source_provider !== 'wudi' ||
        row.product_id !== product_id ||
        row.sku_id !== sku_id
      )
        throw invalid()
      if (row.order_id) {
        if (row.order_id !== order_id || row.order_no !== order_no) throw invalid()
      } else {
        if (row.status !== 'inventory' || row.attempt_id || row.revoked_at) throw invalid()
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
