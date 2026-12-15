"""Offline tests using an ephemeral signing key, synthetic reports and a fake mailer."""
from datetime import datetime
import hashlib
import hmac
import os
import unittest

import watch


class WatchTests(unittest.TestCase):
    def setUp(self):
        self.key = os.urandom(32)
        self.now = 1800000000

    def sample(self, status='OK', skew=0, age=0):
        received = self.now - age
        payload = f'v1.{received + skew}.{status}'.encode()
        sig = hmac.new(self.key, payload, hashlib.sha256).hexdigest()
        return f'{received}.123 '.encode() + payload + b'.' + sig.encode()

    def test_only_authenticated_recent_reports_are_accepted(self):
        msg = self.sample()
        self.assertEqual(watch.decode(msg, self.key, self.now), (self.now, self.now, 'OK'))
        for bad in (msg.replace(b'OK', b'HUNG'), msg[:-1], self.sample(skew=91),
                    self.sample(age=481), self.sample('LOST'), self.sample(age=-3)):
            self.assertIsNone(watch.decode(bad, self.key, self.now))

    def test_duplicate_and_old_samples_cannot_extend_health(self):
        t = self.now
        state = watch.fresh(t)
        self.assertIsNone(watch.advance(state, [(t, t, 'OK'), (t + 30, t, 'OK')], t + 30))
        self.assertEqual(state['consecutive'], 1)
        self.assertEqual(watch.advance(state, [(t + 50, t - 1, 'OK')], t + 210), 'alarm')
        self.assertEqual(state['incident'], 'LOST')

    def test_alarm_and_recovery_each_sent_once(self):
        t = self.now
        state = watch.fresh(t)
        events = []

        def send(event, state, now):
            events.append((event, now))

        for i, status in enumerate(('OK', 'OK', 'HUNG', 'HUNG', 'HUNG', 'OK', 'OK', 'OK')):
            now = t + 60 * i
            event = watch.advance(state, [(now, now, status)], now)
            watch.deliver(state, event, now, send)
        self.assertEqual(events, [('alarm', t + 180), ('recovery', t + 360)])

    def test_regular_report_does_not_claim_payment_success(self):
        t = int(datetime(2026, 12, 15, 9, tzinfo=watch.BEIJING).timestamp())
        state = watch.fresh(t - 60)
        watch.advance(state, [(t - 60, t - 60, 'OK'), (t, t, 'OK')], t)
        calls = []
        for now in (t, t + 30):
            watch.regular(state, None, now, lambda *args: calls.append(args[0]), lambda s: None)
        self.assertEqual(calls, ['normal'])
        self.assertIn('商城回调及发货需另行核实', watch.render('normal', state, t)[1])


if __name__ == '__main__':
    unittest.main()
