import { Problem, terminal } from './security.mjs'
import { sessionObject } from './wudi-v2.mjs'

const stale = () => new Problem('STALE_ORDER', '请使用原卡密重新核验。', 409)
const iso = value => Number.isFinite(value) ? new Date(value).toISOString() : null
export const cdkCheckLifetime = 15 * 60 * 1000

// The deployed customer form speaks protocol 2. Keep CDK's own order, ticket,
// request id and device in the existing service. Polls never issue a confirmation.
export function checkoutView(view) {
  if (view?.provider !== 'legacy') return view
  const waiting = !view.submitted && ['preview', 'checked', 'blocked'].includes(view.state)
  const state = waiting ? 'awaiting_customer'
    : ['declined', 'failed_precharge'].includes(view.state) ? 'failed'
    : view.state === 'used' && view.credit_pending ? 'manual_review' : view.state
  return {
    ...view, state, protocol: 2, can_check: waiting && view.can_check !== false,
    can_retry: false, confirmation: null,
    card: { plan_name: view.plan, region: view.country, require_plus_promo: view.require_plus_promo === true },
  }
}

function subscription(view) {
  const d = view.preflight_details
  if (!d || !view.email) return null
  return {
    email: view.email, accountCount: 1,
    accounts: [{ selected: true, plan: d.current_plan, active: d.active,
      expiresAt: iso(d.active_until), willRenew: d.will_renew, currency: d.settlement_currency }],
  }
}

export async function cdkCheckout(service, action, input, device) {
  const card = service.card(input.code)
  service.assertUsable(card)
  service.routing.require(card, 'legacy')
  if (!card.attempt_id || card.attempt_id !== input.attempt_id) throw stale()
  const attempt = service.attempt(input.attempt_id, device)
  if (attempt.card_id !== card.id) throw stale()
  if (action === 'partner-confirm') {
    if (input.confirmed !== true || typeof input.confirmation !== 'string' || !input.confirmation)
      throw new Problem('CONFIRM_REQUIRED', '请核对并确认账号与套餐。', 409)
    if (!attempt.submitted_at && !terminal(attempt.state) &&
        (attempt.state !== 'checked' || attempt.checked_at + cdkCheckLifetime <= Date.now()))
      throw new Problem('PREFLIGHT_EXPIRED', '请重新进行账号预检。', 409)
    return checkoutView(await service.redeem(attempt.id, input.confirmation, true, device))
  }
  if (action !== 'partner-check') throw stale()
  if (input.acknowledged !== true)
    throw new Problem('ACKNOWLEDGEMENT_REQUIRED', '请先阅读并同意账号预检说明。', 409)
  if (service.data(attempt).product === 'gpt') sessionObject(input.session)
  let result
  try {
    result = await service.preflight(attempt.id, input.session, device)
  } catch (error) {
    if (error.code === 'PREFLIGHT_INCOMPLETE')
      throw new Problem('UPSTREAM_RESPONSE', '服务方返回的预检结果不完整，本次未提交充值。', 502)
    throw error
  }
  const view = checkoutView(result)
  const current = service.attempt(attempt.id, device)
  const details = subscription(result)
  if (result.state === 'blocked') {
    const code = result.plan_mismatch ? 'ACCOUNT_PLAN_INCOMPATIBLE' : 'PREFLIGHT_BLOCKED'
    return { ...view, preflight: { status: 'failed', code, message: result.blocking_reason, subscription: details } }
  }
  if (!view.can_check || current.state !== 'checked' || !result.confirmation ||
      service.data(current).confirmation !== result.confirmation) throw stale()
  return { ...view, confirmation: result.confirmation,
    preflight: { status: 'ready', expiresAt: iso(current.checked_at + cdkCheckLifetime), subscription: details } }
}
