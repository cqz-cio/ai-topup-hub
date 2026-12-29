// Use the account's expiry, never the lifetime of the preflight authorization.
function subscriptionExpiryMs(value) {
  if (typeof value === 'number') {
    return new Date(value < 1e12 ? value * 1000 : value).getTime();
  }
  return typeof value === 'string' ? Date.parse(value) : NaN;
}

export function remainingSubscriptionTime(account, now = Date.now()) {
  const expiry = subscriptionExpiryMs(account.expiresAt);
  if (!Number.isFinite(expiry)) {
    return account.active === true ? { text: '暂未提供' } : null;
  }
  const left = expiry - now;
  if (left <= 0) return { text: '已到期' };
  const hour = 3_600_000;
  const hours = Math.floor(left / hour);
  if (hours === 0) return { text: '不足 1 小时', nextChange: expiry };
  return {
    text: `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`,
    // An exact number of hours remains valid through this millisecond.
    nextChange: expiry - hours * hour + 1,
  };
}
