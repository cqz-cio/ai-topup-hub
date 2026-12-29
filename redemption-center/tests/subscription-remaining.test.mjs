import test from 'node:test';
import assert from 'node:assert/strict';
import { remainingSubscriptionTime } from '../src/subscriptionRemaining.js';

const now = Date.parse('2026-12-23T08:00:00Z');
const hour = 3_600_000;
const after = ms => ({ active: true, expiresAt: new Date(now + ms).toISOString() });

for (const [ms, label] of [
  [32 * 24 * hour + 59_999, '32 天 0 小时'],
  [(15 * 24 + 8) * hour + 3_599_999, '15 天 8 小时'],
  [24 * hour, '1 天 0 小时'],
  [24 * hour - 1, '0 天 23 小时'],
  [hour, '0 天 1 小时'],
  [hour - 1, '不足 1 小时'],
  [1, '不足 1 小时'],
  [0, '已到期'],
  [-1, '已到期'],
]) {
  test(`remaining at ${ms} ms is ${label}`, () => {
    const account = after(ms);
    const { text, nextChange } = remainingSubscriptionTime(account, now);
    assert.equal(text, label);
    if (ms <= 0) return assert.equal(nextChange, undefined);
    assert.ok(nextChange > now && nextChange <= now + ms);
    assert.equal(remainingSubscriptionTime(account, nextChange - 1).text, label);
    assert.notEqual(remainingSubscriptionTime(account, nextChange).text, label);
  });
}

test('the same expiry in different time zones and timestamp units gives the same duration', () => {
  const expiry = now + 49 * hour;
  for (const expiresAt of ['2026-12-25T17:00:00+08:00', '2026-12-25T09:00:00Z', expiry, expiry / 1000]) {
    assert.equal(remainingSubscriptionTime({ expiresAt }, now).text, '2 天 1 小时');
  }
});

test('missing or unusable account expiry never falls back to authorization or billing dates', () => {
  for (const expiresAt of [undefined, null, '', 'bad-date', false, NaN, Infinity]) {
    const account = { expiresAt, startedAt: after(-hour).expiresAt, preflight: after(hour) };
    assert.equal(remainingSubscriptionTime(account, now), null);
    assert.deepEqual(remainingSubscriptionTime({ ...account, active: true }, now), { text: '暂未提供' });
  }
});
