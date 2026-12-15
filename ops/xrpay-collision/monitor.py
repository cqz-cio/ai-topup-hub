"""Read-only XRPay same-amount exposure check. No network, notifications or payment writes."""
import argparse
from collections import defaultdict
import json
from pathlib import Path
import sqlite3
import time
from contextlib import closing

# The current shop uses one collection account. Consider all XRPay channel rows
# together. Multiple channel IDs need not identify different receiving accounts.
SQL = """
SELECT id, order_id, channel_id, amount, status,
       (julianday(created_at)-2440587.5)*86400 AS start_at,
       (julianday(paid_at)-2440587.5)*86400 AS paid,
       (julianday(expired_at)-2440587.5)*86400 AS expires,
       (julianday(superseded_at)-2440587.5)*86400 AS replaced,
       (julianday(updated_at)-2440587.5)*86400 AS last_change
FROM payments
WHERE provider_type='epay' AND channel_type='alipay' AND currency='CNY'
  AND (CASE WHEN json_valid(provider_payload) THEN json_extract(provider_payload,'$.xrpay_alipay') END = 1
       OR xr_pay_receipt_hash IS NOT NULL)
  AND (status='pending' OR MAX(COALESCE(julianday(created_at),0), COALESCE(julianday(updated_at),0),
       COALESCE(julianday(paid_at),0), COALESCE(julianday(expired_at),0),
       COALESCE(julianday(superseded_at),0)) >= julianday(?, 'unixepoch')
       OR julianday(created_at) IS NULL)
ORDER BY start_at, id LIMIT 50001
"""


def check(path, now, hours=24, grace=300):
    start = now - hours * 3600
    deadline = time.monotonic() + 8
    with closing(sqlite3.connect(path.resolve(strict=True).as_uri() + '?mode=ro',
                                 uri=True, timeout=2)) as db:
        db.execute('PRAGMA query_only=ON')
        db.set_progress_handler(lambda: time.monotonic() >= deadline, 5000)
        rows = db.execute(SQL, (start - grace,)).fetchall()
    if len(rows) > 50000:
        raise ValueError('scan limit')
    windows = defaultdict(list)
    risk = set()
    sample = []
    for pid, oid, cid, amount, status, opened, paid, expires, replaced, updated in rows:
        if (opened is None or opened > now + 2 or not isinstance(amount, (int, float))
                or amount <= 0 or abs(amount * 100 - round(amount * 100)) > 1e-5):
            raise ValueError('invalid payment fields')
        if status == 'success' and paid is None:
            raise ValueError('missing confirmation time')
        end = paid if paid is not None else expires
        if status != 'pending' and paid is None:
            end = max((n for n in (end, replaced, updated) if n is not None), default=None)
        # Replacing a URL does not prove that the old QR code can no longer collect.
        if end is None:
            end = now
        if end < opened - 0.002:
            raise ValueError('inconsistent payment interval')
        if end + grace < start:
            continue
        cents = round(amount * 100)
        key = ('order', oid) if oid else ('payment', pid)
        active = [x for x in windows[cents] if x[0] + grace >= opened]
        for until, prev_key, prev_pid, prev_cid in active:
            if prev_key == key:
                continue
            if max(opened, start) > min(end, until) + grace:
                continue
            risk.update((pid, prev_pid))
            if len(sample) < 20:
                sample.append({'payment_ids': [prev_pid, pid], 'same_channel': prev_cid == cid,
                               'grace_only': max(opened, start) > min(end, until)})
        active.append((end, key, pid, cid))
        windows[cents] = active
        if len(active) > 1000 or time.monotonic() >= deadline:
            raise ValueError('too many records')
    return {'state': 'REVIEW' if risk else ('CLEAR' if rows else 'NO_DATA'),
            'hours': hours, 'grace_seconds': grace, 'payments_checked': len(rows),
            'at_risk_payments': len(risk), 'examples': sample}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('database', type=Path)
    parser.add_argument('--hours', type=int, default=24, choices=range(1, 169), metavar='1-168')
    parser.add_argument('--grace', type=int, default=300, choices=range(0, 3601), metavar='0-3600')
    args = parser.parse_args()
    try:
        report = check(args.database, time.time(), args.hours, args.grace)
    except (sqlite3.Error, OSError, ValueError, OverflowError) as exc:
        report = {'state': 'UNKNOWN', 'reason': type(exc).__name__}
    print(json.dumps(report, ensure_ascii=False))
    raise SystemExit({'CLEAR': 0, 'REVIEW': 1, 'NO_DATA': 2, 'UNKNOWN': 3}[report['state']])
