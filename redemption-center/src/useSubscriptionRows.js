import React from 'react';
import { remainingSubscriptionTime } from './subscriptionRemaining.js';

// One local timer for all accounts, including a finished query with no more polls.
export function useSubscriptionRows(accounts) {
  const [, refresh] = React.useReducer(value => value + 1, 0);
  const now = Date.now();
  const times = (accounts ?? []).map(account => remainingSubscriptionTime(account, now));
  const next = times.reduce((min, time) => Math.min(min, time?.nextChange ?? Infinity), Infinity);
  React.useEffect(() => {
    if (!Number.isFinite(next)) return;
    const timer = setTimeout(refresh, Math.max(0, next - Date.now()));
    return () => clearTimeout(timer);
  }, [next]);

  // Keep 小时 together in the narrow column of a mobile preflight card.
  return times.map(time => time ? [['剩余时长', React.createElement('span', {
    style: { display: 'block', wordBreak: 'keep-all', textWrap: 'balance', wordSpacing: '-0.1em' },
  }, time.text)]] : []);
}
