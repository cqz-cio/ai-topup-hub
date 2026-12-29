import { Problem } from './security.mjs'

// The seven shop rows use single SKUs. Never infer a customer's purchase from a label.
const catalog = new Map([
  [130, [139, 150]], [46, [46, 250]], [47, [47, 500]], [131, [140, 750]],
  [48, [48, 1000]], [132, [141, 1500]], [49, [49, 2500]],
])

const mismatch = () => new Problem('CREDIT_OFFER_MISMATCH',
  '未能核对菲律宾点数和订单面额。请保留订单号联系客服，暂勿重复兑换。', 409)
const badRoute = () => new Problem('CARD_ROUTE_REVIEW',
  '点数卡的来源与订单不一致，请联系商家核对。', 409)
const clean = v => typeof v === 'string' ? v.normalize('NFKC').toLowerCase().trim() : ''
const paid = v => /^(?:chatgpt[ _-]*)?(?:go|plus|pro(?:[ _-]?(?:lite|max|\d+x))?)(?:[ _-](?:monthly|annual|yearly))?$/.test(clean(v))
const ph = v => /^(?:ph|phl|philippines|菲律宾|菲律賓|菲区|菲區|菲律宾\s*\(ph(?:\/php)?\))$/.test(clean(v))
const php = v => clean(v) === 'php'

export function creditPoints(row) {
  const entry = catalog.get(row?.product_id)
  if (!entry) {
    if (row?.sku_id && [...catalog.values()].some(([sku])=>sku===row.sku_id)) throw mismatch()
    return null
  }
  if (row.sku_id !== entry[0]) throw mismatch()
  return entry[1]
}

export function checkCreditDelivery(meta,reference,records) {
  if (!creditPoints(meta)) return
  if (reference !== 'shop:1:order:' + meta.order_id ||
      records.some(row => row.account || !['legacy','wudi'].includes(row.provider))) throw badRoute()
}

export function sameCreditOrder(card,meta,site) {
  if (!creditPoints(card) && !creditPoints(meta)) return
  if (card.product_id !== meta?.product_id || card.sku_id !== meta?.sku_id ||
      card.order_id !== meta?.order_id || card.source_provider !== site) throw badRoute()
}

// Supported card names must describe credits, never a subscription or bundle.
// Unknown formats stay blocked until the supplier's contract is verified.
function offerName(value) {
  const name = clean(value).replace(/(\d),(?=\d{3}\b)/g,'$1')
    .replace(/^(?:菲律宾|菲律賓|菲区|philippines)\s*(?:\(ph\/php\))?\s*/,'')
    .replace(/[\s_|-]*(?:\((?:ph|php|菲律宾|菲区)\)|菲律宾|菲区|philippines|ph)(?:[\s_-]*20\d{6})?$/,'')
    .replace(/[\s_-]+/g,'')
    .replace(/^(?:chatgpt)?(?:codex)?/,'')
  const match = /^(?:([1-9]\d{1,4})(?:credits?|点数|點數|点|點)|(?:credits?|点数|點數)([1-9]\d{1,4}))(?:充值|儲值)?$/.exec(name)
  if (match) return Number(match[1] || match[2])
  if (/^(?:credits?|点数|點數)$/.test(name)) return null
  return false
}

function amounts(v) {
  return [v.credit_amount,v.credits,v.points].filter(x=>x!=null).map(x=>
    (typeof x==='string' || typeof x==='number') && /^[1-9]\d{1,4}$/.test(String(x)) ? Number(x) : false)
}

// Reduce upstream entitlement fields to a number, without retaining arbitrary payloads.
export function phOffer(v) {
  if (!v || (v.require_plus_promo != null && v.require_plus_promo !== false) || v.duration_months > 0) return null
  const regions=[v.region,v.payment_country,v.region_name].filter(x=>x!=null && x!=='')
  if (!regions.length || !regions.every(ph)) return null
  if ([v.payment_currency,v.billing_currency].some(x=>x!=null && !php(x))) return null
  if (v.product!=null && !['gpt','chatgpt','codex','credits','gpt_credits','codex_credits'].includes(clean(v.product))) return null
  if (v.plan_flow && !/^(?:direct|credits?|codex_credits|credit_topup|credit_purchase)$/.test(clean(v.plan_flow))) return null
  const names=[v.plan,v.plan_name].filter(x=>x!=null && x!=='').map(offerName)
  if (!names.length || names.includes(false)) return null
  const values=[...names.filter(x=>x!==null),...amounts(v)]
  return values.length && values.every(x=>x===values[0]) && values[0] ? values[0] : null
}

export function requireCreditOffer(points,actual) {
  if (points && actual !== points) throw mismatch()
}

export function checkWudiReceipt(points,reply,previous,request) {
  if (!points) return
  if (!reply?.id || (previous.id && reply.id!==previous.id) ||
      (reply.client_request_id && reply.client_request_id!==request)) throw mismatch()
  // Only an already verified order may omit the entitlement on later polls.
  requireCreditOffer(points, reply.card ? reply.phCreditPoints : previous.phCreditPoints)
}

export function consistentReceipt(points,result) {
  if (!points) return true
  if (!result || amounts(result).some(x=>x!==points)) return false
  if (result.product!=null && clean(result.product)!=='gpt') return false
  if (result.duration_months>0 || (result.require_plus_promo!=null && result.require_plus_promo!==false)) return false
  if ([result.payment_country,result.region,result.region_name].some(x=>x!=null && !ph(x))) return false
  if ([result.payment_currency,result.billing_currency].some(x=>x!=null && !php(x))) return false
  if (result.plan!=null || result.plan_name!=null) {
    return phOffer({...result,region:result.region??'PH'})===points
  }
  return true
}

function eligible(plan,active,currency,until) {
  if (active !== true || !paid(plan) || (until != null && !(Number.isFinite(until) && until>Date.now())))
    throw new Problem('CREDIT_SUBSCRIPTION_REQUIRED','点数充值需要有效付费订阅。请先核对账号和订阅有效期。',409)
  if (!php(currency))
    throw new Problem('CREDIT_PHP_REQUIRED','这张点数卡只适用于以菲律宾比索（PHP）结算的账号，请核对账单币种。',409)
}

export function checkWudiAccount(points,check) {
  if (!points || check?.status !== 'ready') return
  const summary=check.subscription
  const selected=summary?.accounts?.filter(a=>a.selected===true) || []
  if (selected.length!==1 || !summary?.email || (check.currentPlan && !paid(check.currentPlan)))
    throw new Problem('CREDIT_ACCOUNT_UNVERIFIED','预检未能确认目标付费账号，请重新核对。',409)
  const a=selected[0]
  if ([a.plan,a.planType,a.subscriptionPlan].some(v=>/^(?:chatgpt[ _-]?)?free$/i.test(clean(v))) ||
      (a.subscriptionStatus && !['active','paid'].includes(clean(a.subscriptionStatus))))
    throw new Problem('CREDIT_SUBSCRIPTION_REQUIRED','预检未能确认有效付费订阅。',409)
  eligible(a.plan || a.subscriptionPlan || a.planType,a.active,a.currency,
    a.expiresAt==null ? null : Date.parse(a.expiresAt))
}

export function checkCdkAccount(points,details,raw) {
  if (!points) return
  // A last transaction in PHP is not proof of the current subscription's currency.
  if (raw.has_active_subscription===false || raw.subscription_has_active===false ||
      (raw.subscription_active_until!=null && !Number.isFinite(details.active_until)))
    throw new Problem('CREDIT_SUBSCRIPTION_REQUIRED','点数充值需要有效付费订阅。',409)
  const currencies=[raw.settlement_currency,raw.billing_currency].filter(x=>x!=null)
  eligible(details.current_plan,details.active,currencies.length && currencies.every(php) ? 'PHP' : null,details.active_until)
}

export function requireCreditAuthorization(points,proof,checkedAt) {
  if (!points) return
  if (proof?.points!==points || !Number.isFinite(checkedAt) || checkedAt+120000<=Date.now() ||
      (proof.until!=null && !(proof.until>Date.now())))
    throw new Problem('PREFLIGHT_EXPIRED','点数预检已失效，请重新核验账号。',409)
}
