import React from "react";
import {api, extractCard} from "./api.js";
import {requestFailure, responseFeedback} from "./feedback.js";
import {useStageNotices} from "./StepNotice.jsx";

const permitsCheck = result => Boolean(result?.attempt_id && result.can_check &&
  ["awaiting_customer","retryable_no_task"].includes(result.state));
const withoutAuthorization = current => current && {...current,preflight:null,confirmation:null};

export function useRedemptionSteps({initialCode, onChange, onResult, request, isFinished}) {
  const [code,setCode] = React.useState(initialCode);
  const [result,setResult] = React.useState(null);
  const [session,setSession] = React.useState("");
  const [acknowledged,setAcknowledged] = React.useState(false);
  const [confirmed,setConfirmed] = React.useState(false);
  const [now,setNow] = React.useState(Date.now);
  const [blocked,setBlocked] = React.useState(false);
  const [awaitingOrder,setAwaitingOrder] = React.useState(false);
  const activeCode = React.useRef("");
  const {notices,show,clear,clearSource} = useStageNotices();
  const checkingAccount = ["queued","running"].includes(result?.preflight?.status);
  const canCheck = permitsCheck(result) && !blocked && !awaitingOrder;
  const canConfirm = canCheck && result?.preflight?.status === "ready" &&
    Boolean(result.confirmation) && Date.parse(result.preflight.expiresAt) > now;

  React.useEffect(()=>{
    const id=setInterval(()=>setNow(Date.now()),1000);
    return ()=>clearInterval(id);
  },[]);

  function reset() {
    request.invalidate(); activeCode.current="";
    setResult(null); setSession(""); setAcknowledged(false); setConfirmed(false);
    setBlocked(false); setAwaitingOrder(false); clear();
  }

  function editSession(value) {
    request.invalidate(); setSession(value); setConfirmed(false);
    setResult(withoutAuthorization); clear("session","confirm");
  }

  function stageFailure(phase, notice, reveal) {
    if (phase==="check" || phase==="checkStatus" || phase==="confirm") {
      if (notice.pane==="card" || notice.pane==="order") {
        setBlocked(true); setConfirmed(false); setResult(withoutAuthorization);
        clear("session","confirm");
      } else if (notice.id==="preflightExpired" || notice.id==="confirmExpired") {
        setConfirmed(false); setResult(withoutAuthorization);
      }
    }
    if (phase==="confirm") {
      const wait=["confirmPending","confirmRate","confirmAccountRejected"].includes(notice.id);
      setAwaitingOrder(wait);
      show(wait?"confirm-pending":"confirm",notice,reveal);
    } else {
      show(phase,notice,reveal);
    }
  }

  async function validateCard(event, retry=false) {
    event?.preventDefault();
    reset();
    let value;
    try {value=extractCard(code);} catch(error){show("card",requestFailure("card",error),true);return;}
    activeCode.current=value;
    await request.run(
      ()=>api(retry?"partner-retry":"partner-link",{code:value,...(retry?{confirmed:true}:{})}),
      next=>{
        setResult(next); onResult(next);
        if ((next.provider !== 'legacy' || next.protocol === 2) && next.protocol !== 1 && !next.redeem_url) show("card",responseFeedback("card",next),true);
        onChange();
      }, error=>show("card",requestFailure("card",error),true));
  }

  function acceptCheck(next,phase,reveal) {
    const notice=responseFeedback(phase,next);
    setResult(next); clearSource("checkStatus");
    if (notice.id==="preflightReady") {
      clear("session","confirm");
    } else if (next.preflight?.status==="failed" || notice.pane!=="session" || notice.id==="preflightExpired") {
      stageFailure(phase,notice,reveal);
    } else {
      show(phase,notice,false);
    }
  }

  async function checkAccount(event) {
    event.preventDefault();
    if (!canCheck || request.busy || checkingAccount || !acknowledged || !session.trim()) return;
    const body={code:activeCode.current,attempt_id:result.attempt_id,session,acknowledged};
    setConfirmed(false); setResult(withoutAuthorization); clear("session","confirm");
    await request.run(()=>api("partner-check",body),next=>{
      setSession(""); acceptCheck(next,"check",true); onResult(next);
    },error=>stageFailure("check",requestFailure("check",error),true));
  }

  function acceptOrder(next, source, reveal=false) {
    const legacy=next.protocol===1 || next.redeem_url;
    const keepCheck=permitsCheck(next) && next.attempt_id===result?.attempt_id && !awaitingOrder;
    setResult(previous=>keepCheck && previous?.attempt_id===next.attempt_id && previous.preflight ?
      {...next,preflight:previous.preflight,confirmation:previous.confirmation} : next);
    if (legacy) { clear(); return; }
    if (next.query_error) {
      show(source,responseFeedback("order",next),reveal);
      return;
    }
    clearSource("order-poll"); clearSource("order-manual");
    if (permitsCheck(next) && notices.card?.source==="card" &&
        ["cardWait","cardQueryFailed","cardUnknown"].includes(notices.card.id)) {
      show("card",responseFeedback("card",next));
    }
    const orderAdvanced=isFinished(next.state) || ["queued","running","processing","manual_review","captcha_required"].includes(next.state);
    if (awaitingOrder && !permitsCheck(next) && !orderAdvanced) {
      show("confirm-pending",responseFeedback("confirm",{}));
      return;
    }
    if (permitsCheck(next) || orderAdvanced) {
      setAwaitingOrder(false); clearSource("confirm-pending");
    }
    if (!permitsCheck(next) && orderAdvanced) {
      clear("card","session","confirm"); setConfirmed(false);
      show("order-status",responseFeedback("order",next),reveal);
    } else if (reveal || awaitingOrder || ["uncertain","submitting"].includes(next.state)) {
      show("order-status",responseFeedback("order",next),reveal);
    }
  }

  async function confirmRedemption() {
    if (!canConfirm || !confirmed || request.busy) return;
    const body={code:activeCode.current,attempt_id:result.attempt_id,confirmation:result.confirmation,confirmed};
    setSession(""); setConfirmed(false); setAwaitingOrder(true); setResult(withoutAuthorization);
    clear("confirm","session","order");
    await request.run(()=>api("partner-confirm",body),next=>{
      setResult(next); onResult(next);
      const notice=responseFeedback("confirm",next);
      if (notice.pane==="order") {setAwaitingOrder(false); clear("card"); show("order-status",notice,true);}
      else stageFailure("confirm",notice,true);
      onChange();
    },error=>stageFailure("confirm",requestFailure("confirm",error),true));
  }

  const refresh=()=>request.run(()=>api("result-by-code",{code:activeCode.current}),next=>{
    acceptOrder(next,"order-manual",true); onResult(next);
  },error=>show("order-manual",requestFailure("order",error),true));

  const attemptId=result?.attempt_id, orderState=result?.state, checkState=result?.preflight?.status;
  const generation=request.generation.current;
  React.useEffect(()=>{
    if ((result?.provider==='legacy' && result.protocol!==2) || !attemptId || !activeCode.current || isFinished(orderState) || request.busy) return;
    let stopped=false,timer;
    const card=activeCode.current;
    const current=()=>!stopped && generation===request.generation.current && card===activeCode.current;
    const poll=async()=>{
      try {
        const next=await api(checkingAccount?"partner-check-status":"result-by-code",
          checkingAccount?{code:card,attempt_id:attemptId}:{code:card});
        if (!current()) return;
        if (checkingAccount) acceptCheck(next,"checkStatus",next.preflight?.status==="failed");
        else acceptOrder(next,"order-poll");
      } catch(error) {
        if (!current()) return;
        if (checkingAccount) stageFailure("checkStatus",requestFailure("checkStatus",error),false);
        else show("order-poll",requestFailure("order",error),false);
      }
      if (current()) timer=setTimeout(poll,4000);
    };
    timer=setTimeout(poll,4000);
    return ()=>{stopped=true;clearTimeout(timer);};
  },[attemptId,orderState,checkState,request.busy,generation,awaitingOrder,notices.card?.id]);

  return {code,setCode,result,session,acknowledged,setAcknowledged,confirmed,setConfirmed,
    checkingAccount,canCheck,canConfirm,notices,reset,editSession,validateCard,checkAccount,confirmRedemption,refresh};
}
