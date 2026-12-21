// Only the action that produced a response can interpret it. Never show arbitrary service text in an error notice.
const outcomes = {
  format: {"title":"Session 格式有误","detail":"输入内容无法识别为完整的 JSON 对象。请检查内容是否完整，或是否多带了其他文字。","input":true},
  objectOrSize: {"title":"输入内容不符合格式或大小要求","detail":"请输入完整的 JSON 对象，大小在 190 KB 以内。","input":true},
  size: {"title":"本次预检内容过大","detail":"输入内容超过接口允许的大小。请检查是否重复粘贴或带入了无关内容。","input":true},
  login: {"title":"登录状态无效","detail":"服务方未接受这份登录信息，本次未提交兑换。请重新登录目标账号后再预检。","input":true},
  expiredLogin: {"title":"登录状态已过期","detail":"请重新登录目标账号，更新输入内容后再预检。本次未提交兑换。","input":true},
  preflightExpired: {"title":"本次预检授权已失效","detail":"请在当前浏览器重新进行账号预检，预检通过后再确认兑换。","input":true},
  promoNo: {"title":"账号不符合半价资格","detail":"服务方已确认这个账号不符合本次半价优惠条件。请核对购买的套餐。"},
  promoUnknown: {"title":"暂时无法确认半价资格","detail":"服务方还没能确认这个账号的优惠资格。请稍后在原订单重新预检。"},
  plan: {"title":"当前订阅与卡密套餐不兼容","detail":"请核对账号当前的订阅套餐、订阅来源，以及这张卡支持的套餐。"},
  account: {"title":"核验账号不一致","detail":"服务方核对到的账号与本次填写的目标账号不一致，请核对目标账号后重新预检。","input":true},
  retryAccount: {"title":"继续原订单需要使用原账号","detail":"本次提供的账号与原订单账号不一致。请核对原订单使用的账号。","input":true},
  busy: {"title":"已有预检正在处理","detail":"请等待这次预检的结果，稍后查看原记录。","tone":"info"},
  queue: {"title":"当前预检名额已满","detail":"服务方或本站暂时无法再接受新的预检。请稍候再试。","tone":"info"},
  rate: {"title":"预检请求受到限制","detail":"当前可处理的请求已达上限。请稍候再试。","tone":"info"},
  timeout: {"title":"账号预检超时","detail":"在等待时间内没有取得核验结果。请先查看原预检进度，再按页面提示继续。"},
  unavailable: {"title":"账号预检服务暂不可用","detail":"服务方目前无法核验账号。请稍后重试，如果持续出现，可以联系客服。"},
  access: {"title":"兑换服务连接异常","detail":"本站与服务方的连接认证未通过，请联系客服处理。"},
  response: {"title":"暂时无法读取预检结果","detail":"服务方返回的数据无法识别。请稍后查询原记录。"},
  service: {"title":"暂时无法完成预检","detail":"预检服务请求未完成。请稍后查看原记录，如果持续出现，可以联系客服。"},
  network: {"title":"未收到预检结果","detail":"连接中断或响应未送达。请检查网络，再查看原预检进度。"},
  lostPoll: {"title":"暂时查不到预检进度","detail":"本次进度查询没有取得结果。请稍后继续查询原记录。","tone":"info"},
  noAck: {"title":"请先勾选预检说明","detail":"阅读并勾选账号预检说明后，再点击「开始账号预检」。"},
  orderExpired: {"title":"原订单的确认时限已过","detail":"请用原卡密查看订单，再按页面提示继续。"},
  orderChanged: {"title":"这次操作对应的订单已更新","detail":"请用原卡密打开最新订单，按最新进度继续。"},
  orderLocked: {"title":"当前订单不能开始预检","detail":"请先查询原订单状态，再按页面提示继续。"},
  orderNotFound: {"title":"未找到本次兑换记录","detail":"请用原卡密重新核对订单。如果仍查不到，请联系客服。"},
  providerChanged: {"title":"原订单的服务连接已变更","detail":"请保留原订单并联系客服核对。"},
  cardUnavailable: {"title":"卡密当前不可用","detail":"请核对这张卡的状态，如果持续出现，可以联系发卡方。"},
  cardInvalid: {"title":"卡密已失效","detail":"这张卡当前无法继续兑换，请联系发卡方核对卡密。"},
  cardDisabled: {"title":"卡密已停用","detail":"请联系发卡方核对这张卡的状态。"},
  cardRevoked: {"title":"卡密已销毁","detail":"这张卡已无法继续兑换，请联系发卡方核对原记录。"},
  cardRevoking: {"title":"卡密正在进行销毁核验","detail":"请稍后核对这张卡的状态。","tone":"info"},
  unknown: {"title":"账号预检未通过","detail":"服务方没有提供可确认的具体原因。请稍后重新预检，如果仍然失败，可以联系客服。"},
  pending: {"title":"提交结果待确认","detail":"请查询原订单进度，避免重复提交兑换。","tone":"info"},
  orderFailed: {"title":"兑换未完成","detail":"请核对原订单的失败原因和处理进度，必要时联系客服。"},
  orderReview: {"title":"原订单需要人工核实","detail":"请保留原订单并联系客服核对处理进度。","tone":"info"},
  missingFields: {"title":"登录信息不完整","detail":"服务方明确指出本次内容缺少核验所需的信息。请检查填写的内容是否完整，然后重新预检。","input":true},
  sourceMismatch: {"title":"订阅来源与套餐要求不符","detail":"服务方确认当前订阅来源不支持这张卡。请核对账号的订阅来源和所购套餐。"},
  nesting: {"title":"输入内容嵌套层级过多","detail":"输入内容超出本站可处理的嵌套层级。请核对填写的内容后重新预检。","input":true},
  fields: {"title":"输入内容的字段不符合要求","detail":"输入内容包含不受支持的字段，或字段数量超过限制。请检查填写的内容。","input":true},
  cardFormat: {"title":"卡密格式有误","detail":"请核对订单交付的本站卡密，完整填写后重新验卡。","input":true},
  cardMultiple: {"title":"检测到多张卡密","detail":"这里一次验证一张卡。请保留一张，或使用「批量兑换」。","input":true},
  cardMissing: {"title":"未找到这张卡密","detail":"请核对订单交付的本站卡密，再重新验卡。","input":true},
  cardManual: {"title":"卡密已有商家确认的状态","detail":"请联系客服核对这张卡的原记录。"},
  cardHistory: {"title":"这张卡已有兑换记录","detail":"请查询原订单的处理进度，避免重复提交。"},
  cardRetry: {"title":"当前记录不能重新发起兑换","detail":"请查询原订单，按该订单的状态继续。"},
  cardRate: {"title":"验卡请求受到限制","detail":"请稍候，再验证这张卡密。","tone":"info"},
  cardWait: {"title":"卡密正在核验","detail":"请等待本次验卡结果。","tone":"info"},
  cardService: {"title":"暂时无法完成验卡","detail":"本次没有取得确定的验卡结果，请稍后继续验证这张卡。"},
  cardRoute: {"title":"需要核对卡密所属兑换站","detail":"请保留本站卡密和订单号，联系商家核对原交付。"},
  stationDown: {"title":"这张卡的兑换站暂不可用","detail":"请稍后使用原卡重试，已提交的充值请查询原订单。"},
  cardReady: {"title":"卡密验证通过","detail":"现在可以填写账号信息，开始账号预检。","tone":"success"},
  cardQueryFailed: {"title":"暂时查不到最新验卡结果","detail":"请稍后查看这张卡的原记录，等待验卡结果。"},
  cardUnknown: {"title":"暂未确认卡密状态","detail":"请核对原卡密并稍后再查，如果持续出现，可以联系客服。"},
  confirmAck: {"title":"请先确认兑换信息","detail":"请核对账号和套餐，并勾选确认说明后再提交。"},
  confirmExpired: {"title":"本次预检授权已失效","detail":"请回到账号预检，重新预检通过后再确认兑换。"},
  confirmRate: {"title":"确认请求受到限制","detail":"请先查询原订单，再按页面提示继续。","tone":"info"},
  confirmPending: {"title":"提交结果待确认","detail":"请查询原订单进度，避免重复提交兑换。","tone":"info"},
  confirmAccountRejected: {"title":"确认时登录信息未获接受","detail":"请先查看原订单的处理结果，再按订单提示继续。"},
  orderRate: {"title":"查询订单的请求受到限制","detail":"请稍后继续查询原订单。","tone":"info"},
  queryUnavailable: {"title":"暂时查不到最新订单状态","detail":"本次查询没有取得新的结果，请稍后继续查询原订单。","tone":"info"},
  queryMissing: {"title":"未查到匹配的原记录","detail":"请核对查询使用的本站卡密，再查询原订单。"},
  orderActive: {"title":"原订单正在处理","detail":"请等待原订单结果，可在此继续查询。","tone":"info"},
  orderDone: {"title":"原订单已完成","detail":"这张卡已有完成记录，可在原订单查看结果。","tone":"success"},
  orderAwaiting: {"title":"原订单等待客户操作","detail":"请查看原订单，按该订单当前允许的步骤继续。","tone":"info"},
  orderCancelled: {"title":"原订单已取消","detail":"请查看原订单记录和该订单当前允许的操作。"},
  orderEmpty: {"title":"尚无可展示的兑换结果","detail":"请核对查询所用的卡密，按页面提示继续。","tone":"info"},
  cardUsedOnly: {"title":"卡密已使用，到账待确认","detail":"请稍后查询原订单，请勿重复充值。","tone":"info"},
  cardUnused: {"title":"卡密未使用","detail":"上游核验时这张卡尚未使用。","tone":"info"},
  orderAction: {"title":"原订单需要进一步验证","detail":"请打开原订单查看需要完成的操作。","tone":"info"},
  orderRetryable: {"title":"原订单可以继续","detail":"请在原订单页面按提示继续。","tone":"info"},
  cardInUse: {"title":"卡密已有使用记录或正在处理","detail":"请在原订单查看最新状态。"},
};
const reasonCodes = {
  SESSION_FORMAT_INVALID: "format",
  SESSION_INVALID: "login",
  BODY_LIMIT: "size",
  PREFLIGHT_EXPIRED: "preflightExpired",
  PLUS_PROMO_INELIGIBLE: "promoNo",
  PLUS_PROMO_UNKNOWN: "promoUnknown",
  ACCOUNT_PLAN_INCOMPATIBLE: "plan",
  ACCOUNT_CHECK_MISMATCH: "account",
  RETRY_ACCOUNT_MISMATCH: "retryAccount",
  BUSY: "busy",
  RATE_LIMITED: "rate",
  ACCOUNT_CHECK_TIMEOUT: "timeout",
  ACCOUNT_CHECK_UNAVAILABLE: "unavailable",
  PARTNER_UNAUTHORIZED: "access",
  UPSTREAM_RESPONSE: "response",
  SERVICE_UNAVAILABLE: "service",
  ACKNOWLEDGEMENT_REQUIRED: "noAck",
  INTENT_EXPIRED: "orderExpired",
  STALE_ORDER: "orderChanged",
  PREFLIGHT_UNAVAILABLE: "orderLocked",
  ATTEMPT_NOT_FOUND: "orderNotFound",
  INTENT_NOT_FOUND: "orderNotFound",
  RETRY_PROVIDER_CHANGED: "providerChanged",
  CARD_UNAVAILABLE: "cardUnavailable",
  CARD_INVALID: "cardInvalid",
  CARD_DISABLED: "cardDisabled",
  CARD_REVOKED: "cardRevoked",
  CARD_REVOKING: "cardRevoking",
  RESULT_UNCERTAIN: "pending",
  REDEMPTION_FAILED: "orderFailed",
  MANUAL_REVIEW: "orderReview",
  INVALID_CODE: "cardFormat",
  CARD_NOT_FOUND: "cardMissing",
  CARD_IN_USE: "cardInUse",
  LEGACY_RECORD: "cardHistory",
  RETRY_UNAVAILABLE: "cardRetry",
};
const safeMeanings = {
  "当前账号没有半价资格。": "promoNo",
  "当前账号没有半价资格，请核对所购套餐。": "promoNo",
  "暂时无法确认半价资格，可稍后用原链接重试。": "promoUnknown",
  "暂时无法确认半价资格，请稍后在原链接重试。": "promoUnknown",
  "当前订阅与卡密不兼容，请核对套餐和订阅来源。": "plan",
  "当前订阅与卡密不兼容，请核对套餐及订阅来源。": "plan",
  "请粘贴完整 Session JSON 对象。": "format",
  "账号验证暂不可用，可稍后用原链接重试。": "unavailable",
  "账号验证超时，请回到原链接重新核验。": "timeout"
};
function indicatedCause(code,message) {
  const value=String(message||"").trim();
  const errorCode=typeof code==="string"?code:"";
  const either=(expected)=>!errorCode||errorCode===expected;
  const expiredLogin=/^(?:(?:(?:当前|您的?)\s*)?(?:(?:账号的?)?登录(?:状态|会话)?|session)\s*(?:已|已经)过期|(?:your |the )?(?:login )?session (?:has expired|is expired))(?:[，,。]\s*请重新登录(?:后重试|后再试)?)?[。.!！]?$/iu;
  if(either("SESSION_INVALID")&&expiredLogin.test(value))return "expiredLogin";
  if(either("SESSION_FORMAT_INVALID")){
    if(["登录信息缺少必要字段。","登录信息缺少必要字段"].includes(value))return "missingFields";
    if(value==="请粘贴完整 Session JSON 对象，大小不超过 190 KB。")return "objectOrSize";
    if(value==="Session JSON 嵌套过深。")return "nesting";
    if(value==="Session JSON 字段不符合要求。")return "fields";
  }
  if(either("ACCOUNT_PLAN_INCOMPATIBLE")&&value==="当前订阅来源不支持本套餐。")return "sourceMismatch";
  if(either("RATE_LIMITED")&&["已有两个账号正在预检，请稍后再试。","已有账号正在预检，请稍后再试。"].includes(value))return "queue";
  if(Object.hasOwn(reasonCodes,errorCode))return reasonCodes[errorCode];
  // Retain specific, known business meanings even when an unrecognized code accompanies them.
  return Object.hasOwn(safeMeanings,value)?safeMeanings[value]:null;
}

function view(id,pane,adjust={}){
  const sample=outcomes[id];
  if(!sample)throw new Error("Unknown display reason "+id);
  return {id,pane,title:sample.title,detail:sample.detail,input:!!sample.input,tone:sample.tone||"error",...adjust};
}

function cardReason(code,message){
  if(code==="CARD_IN_USE" && message==="卡密已使用，到账待确认。请稍后查询原订单，请勿重复充值。")return "cardUsedOnly";
  if(code==="CARD_ROUTE_REVIEW")return "cardRoute";
  if(code==="PROVIDER_UNAVAILABLE")return "stationDown";
  if(code==="CARD_IN_USE"&&message==="商家已人工确认此卡状态，请联系客服核对。")return "cardManual";
  const codes={LEGACY_RECORD:"cardHistory",RETRY_UNAVAILABLE:"cardRetry",INVALID_CODE:"cardFormat",CARD_NOT_FOUND:"cardMissing",CARD_IN_USE:"cardInUse",CARD_INVALID:"cardInvalid",CARD_DISABLED:"cardDisabled",CARD_REVOKED:"cardRevoked",CARD_REVOKING:"cardRevoking",CARD_UNAVAILABLE:"cardUnavailable"};
  return Object.hasOwn(codes,code)?codes[code]:null;
}

function orderStateView(data){
  const state=data.state;
  const labels={succeeded:"已完成",completed:"已完成",running:"处理中",queued:"排队中",awaiting_customer:"等待客户操作",manual_review:"人工核实",failed:"失败",expired:"确认时限已过"};
  if(data.credit_pending || state==="used")return view("cardUsedOnly","order");
  if(data.query_error)return view("queryUnavailable","order",{detail:"本次查询没有取得新的订单状态。"+(Object.hasOwn(labels,state)?"上次记录为「"+labels[state]+"」。":"")+"请稍后继续查询。"});
  if(state==="unused")return view("cardUnused","order");
  if(["preview","checked","blocked","preview_failed"].includes(state))return view("orderEmpty","order");
  if(["failed","declined","failed_precharge"].includes(state)){
    const why=indicatedCause(data.error_code,data.message);
    const isSpecific=why&&why!=="orderFailed"&&Object.hasOwn(outcomes,why);
    return view("orderFailed","order",isSpecific?{detail:"原订单记录的原因是「"+outcomes[why].title+"」。请根据原订单的处理进度继续。"}:{});
  }
  const states={succeeded:"orderDone",completed:"orderDone",queued:"orderActive",running:"orderActive",processing:"orderActive",uncertain:"pending",submitting:"pending",manual_review:"orderReview",expired:"orderExpired",card_unavailable:"cardUnavailable",awaiting_customer:"orderAwaiting",cancelled:"orderCancelled",captcha_required:"orderAction",retryable_no_task:"orderRetryable",unverified:"orderEmpty"};
  return view(Object.hasOwn(states,state)?states[state]:"queryUnavailable","order");
}

function cardFeedback(event){
  const data=event.response?.data||{},error=event.response?.error||{};
  if(event.clientMessage==="检测到多张卡密，请使用批量功能。")return view("cardMultiple","card");
  if(event.clientMessage==="请粘贴完整的 PAIPLUS 卡密。")return view("cardFormat","card");
  if(data.credit_pending)return view("cardUsedOnly","card");
  if(event.transport)return view("cardService","card");
  const card=cardReason(error.code,error.message);
  if(card)return view(card,"card");
  if(event.response?.ok===false||event.http>=400){
    if(error.code==="RATE_LIMITED"||event.http===429)return view("cardRate","card");
    if(error.code==="LEGACY_RECORD")return view("cardHistory","card");
    if(error.code==="RETRY_UNAVAILABLE")return view("cardRetry","card");
    if(["SERVICE_UNAVAILABLE","UPSTREAM_RESPONSE","PARTNER_UNAUTHORIZED"].includes(error.code)||event.http>=500)return view("cardService","card");
    return view("cardUnknown","card");
  }
  if(data.query_error)return view("cardQueryFailed","card");
  if(data.state==="card_unavailable")return view("cardUnavailable","card");
  if(data.can_check===true&&data.attempt_id&&["awaiting_customer","retryable_no_task"].includes(data.state))return view("cardReady","card",{canStartPrecheck:true});
  if(data.state==="link_pending")return view("cardWait","card");
  return data.state?orderStateView(data):view("cardUnknown","card");
}

function recalculatedCard(code,message,phase){
  const reason=cardReason(code,message);
  if(!reason)return null;
  if(reason==="cardUsedOnly")return view(reason,phase==="order"?"order":"card");
  if(phase==="order"){
    if(reason==="cardMissing"||reason==="cardFormat")return view("queryMissing","order");
    return view(reason,"order",{input:false,detail:"查询原订单时，卡密状态限制了本次查询。请核对原记录或联系发卡方。"});
  }
  const when=phase==="confirm"?"确认兑换":phase==="checkStatus"?"读取预检进度":"开始账号预检";
  return view(reason,"card",{detail:when+"时，本站重新核对了卡密。"+outcomes[reason].detail});
}

function sessionFeedback(event){
  const data=event.response?.data||{},error=event.response?.error||{},poll=event.phase==="checkStatus";
  if(data.credit_pending)return view("cardUsedOnly","card");
  if(event.transport)return view(poll?"lostPoll":"network","session");
  const classify=(code,message)=>{
    const card=recalculatedCard(code,message,event.phase);if(card)return card;
    const id=indicatedCause(code,message);
    if(["orderChanged","orderLocked","orderNotFound","providerChanged","orderExpired"].includes(id))return view(id,"order",{detail:(poll?"读取预检进度":"开始账号预检")+"时，需要先核对原订单。"+outcomes[id].detail});
    if(["pending","orderReview","orderFailed"].includes(id))return view(id,"order");
    return id?view(id,"session"):null;
  };
  if(event.response?.ok===false||event.http>=400){
    if(poll&&["SERVICE_UNAVAILABLE","ACCOUNT_CHECK_UNAVAILABLE","ACCOUNT_CHECK_TIMEOUT","UPSTREAM_RESPONSE"].includes(error.code))return view("lostPoll","session");
    if(!error.code&&(event.http===401||event.http===403))return view(poll?"lostPoll":"service","session");
    const known=classify(error.code,error.message);
    if(known)return known;
    if(event.http===429)return view("rate","session");
    if(event.http===413)return view("size","session");
    if(poll)return view("lostPoll","session");
    return view(event.http>=500?"service":"unknown","session");
  }
  const preflight=data.preflight;
  if(preflight?.status==="failed")return classify(preflight.code,preflight.message)||view("unknown","session");
  if(["queued","running"].includes(preflight?.status))return view("busy","session");
  if(preflight?.status==="ready"){
    if(!data.can_check)return view("orderLocked","order");
    if(!data.confirmation||!(Date.parse(preflight.expiresAt)>(event.now??Date.now())))return view("preflightExpired","session");
    return {id:"preflightReady",pane:"confirm",title:"账号预检通过",detail:"请核对账号和套餐，再确认兑换。",tone:"success"};
  }
  return view(poll?"lostPoll":"unknown","session");
}

function confirmationFeedback(event){
  const error=event.response?.error||{},data=event.response?.data||{};
  if(data.credit_pending)return view("cardUsedOnly","order");
  if(event.transport||event.http>=500)return view("confirmPending","confirm");
  if(event.response?.ok===false||event.http>=400){
    const card=recalculatedCard(error.code,error.message,"confirm");if(card)return card;
    if(error.code==="CONFIRM_REQUIRED")return view("confirmAck","confirm");
    if(error.code==="PREFLIGHT_EXPIRED")return view("confirmExpired","confirm");
    if(error.code==="RATE_LIMITED"||event.http===429)return view("confirmRate","confirm");
    if(error.code==="SESSION_INVALID")return view("confirmAccountRejected","confirm");
    if(["INTENT_EXPIRED","STALE_ORDER","INTENT_NOT_FOUND","ATTEMPT_NOT_FOUND","PREFLIGHT_UNAVAILABLE"].includes(error.code))return view(indicatedCause(error.code,error.message),"order");
    return view("confirmPending","confirm");
  }
  if(data.state==="uncertain"||data.query_error||!data.state)return view("confirmPending","confirm");
  if(["awaiting_customer","retryable_no_task","link_pending"].includes(data.state)){
    if(!data.can_check)return view("confirmPending","confirm");
    if(data.preflight_error_code==="SESSION_INVALID")return view("confirmAccountRejected","confirm");
  }
  return orderStateView(data);
}

function queryFeedback(event){
  if(event.transport)return view("queryUnavailable","order");
  const error=event.response?.error||{};
  if(event.response?.ok===false||event.http>=400){
    const card=recalculatedCard(error.code,error.message,"order");if(card)return card;
    if(error.code==="RATE_LIMITED"||event.http===429)return view("orderRate","order");
    if(error.message==="查询频繁，请稍后重试。")return view("orderRate","order",{title:"查询频繁，请稍后重试"});
    if(["INTENT_NOT_FOUND","ATTEMPT_NOT_FOUND"].includes(error.code))return view("queryMissing","order");
    return view("queryUnavailable","order");
  }
  return orderStateView(event.response?.data||{});
}

export function forStage(event){
  switch(event.phase){
    case "card":return cardFeedback(event);
    case "check":
    case "checkStatus":return sessionFeedback(event);
    case "confirm":return confirmationFeedback(event);
    case "order":return queryFeedback(event);
    default:throw new Error("Unknown operation");
  }
}

export const inputFormatError = reason => ['format','objectOrSize','nesting','fields','missingFields','size','cardFormat','cardMultiple'].includes(reason);
export function requestFailure(phase, error) {
  const http = error?.status;
  const message = typeof error?.message === 'string' ? error.message : '';
  const code = error?.code;
  if (!code && !http) {
    if (['AbortError','TimeoutError','TypeError'].includes(error?.name)) return forStage({phase, transport:'network'});
    if (phase === 'card' && ['检测到多张卡密，请使用批量功能。','请粘贴完整的 PAIPLUS 卡密。'].includes(message)) return forStage({phase,clientMessage:message});
    if (phase === 'order' && ['检测到多张卡密，请使用批量功能。','请粘贴完整的 PAIPLUS 卡密。'].includes(message)) return view('queryMissing','order',{detail:message});
    if (message==='服务暂时不可用，请稍后查询原记录。') return forStage({phase, http:502, response:{ok:false,error:{}}});
  }
  return forStage({phase,http,response:{ok:false,error:{code,message}}});
}
export function responseFeedback(phase, data, now=Date.now()) {
  return forStage({phase,now,response:{ok:true,data}});
}
