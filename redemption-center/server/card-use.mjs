import { Problem, terminal } from './security.mjs';

export const creditPendingMessage='卡密已使用，到账待确认。请稍后查询原订单，请勿重复充值。';

export function knownUsed(card) {
  return !!card.credit_status || card.status==='completed' || card.upstream_card_status==='used';
}

export function blockSpentCharge(card) {
  if(knownUsed(card))throw new Problem('CARD_IN_USE',card.credit_status==='confirmed'?'原订单已确认充值完成，请查询原订单。':creditPendingMessage,409);
}

// Card consumption is independent of the outcome of an order. Only order
// evidence can turn a consumed card into a confirmed successful recharge.
export function orderWithCardUse(card, order) {
  if(!knownUsed(card))return order;
  const view={...order,confirmation:null,can_check:false,can_retry:false,can_resubmit:false,can_open:false};
  if((order.submitted!==false && terminal(order.state)) || order.state==='succeeded')return view;
  return {...view,state:'used',credit_pending:true,message:creditPendingMessage};
}
