"""Single bounded check. Only the timer sends operational alerts, only after explicit arming."""
import argparse
import email.message
import email.utils
import hashlib
import hmac
import json
import os
import re
import smtplib
import sqlite3
import ssl
import sys
import time
from contextlib import closing
from datetime import datetime, timezone, timedelta
from pathlib import Path

BASE = Path('/var/lib/cardnet-xrwatch')
LOG = Path('/var/log/cardnet-xrwatch/samples.log')
DB = Path('/srv/zhixiang/shared/db/shop.db')
STATE = BASE / 'state.json'
EXPIRE = 210
BEIJING = timezone(timedelta(hours=8))
REPORT_HOURS = (9, 21)
REPORT_GRACE = 600
REASONS = {
    'OK': '检测到一个指定路径的幸运木进程，主窗口响应正常。',
    'STOPPED': '未检测到幸运木进程。请检查服务器是否已登录、软件是否退出。',
    'HUNG': '幸运木主窗口持续无响应，请检查程序和系统资源。',
    'DUPLICATE': '发现多个幸运木进程，请检查是否重复启动。',
    'WRONGPATH': '检测到同名程序，但运行路径与已配置版本不符，请核查安装版本。',
    'NOWINDOW': '幸运木仍在运行，但无法确认主窗口响应，请检查窗口或桌面会话。',
    'UNKNOWN': '巡检程序无法读取进程状态，请检查权限和桌面会话。',
    'LOST': '超过 3 分 30 秒未收到有效巡检报告。请检查服务器、桌面登录、网络和巡检任务。'
}
LINE = re.compile(rb'([0-9]{10})\.[0-9]{3} (v1\.([0-9]{10})\.([A-Z]{2,10}))\.([0-9a-f]{64})')


def fresh(now):
    return dict(start=now, last=0, last_sent=0, status='WAITING', consecutive=0,
                incident='', notified='', attempts=0, retry=0, last_mail=0)


def decode(line, key, now):
    m = LINE.fullmatch(line)
    if not m:
        return None
    recv, payload, sent, status, mac = m.groups()
    status = status.decode('ascii')
    recv, sent = int(recv), int(sent)
    if status == 'LOST' or status not in REASONS or abs(recv-sent) > 90:
        return None
    if recv > now + 2 or recv < now - 480:
        return None
    if not hmac.compare_digest(hmac.new(key, payload, hashlib.sha256).hexdigest().encode(), mac):
        return None
    return recv, sent, status


def samples(key, now):
    for path in (LOG.with_suffix('.log.1'), LOG):
        try:
            with path.open('rb') as fh:
                fh.seek(max(0, os.fstat(fh.fileno()).st_size - 32768))
                data = fh.read(32768)
        except FileNotFoundError:
            continue
        for line in data.split(b'\n')[:-1]:
            entry = decode(line, key, now)
            if entry:
                yield entry


def advance(s, reports, now):
    for received, sent, status in reports:
        if sent <= s['last_sent'] or received < s['last']:
            continue
        gap = sent - s['last_sent']
        if s['status'] != status or gap > 150:
            s['consecutive'] = 1
        elif gap >= 25:
            s['consecutive'] = min(99, s['consecutive'] + 1)
        s.update(last=received, last_sent=sent, status=status)
    if now - (s['last'] or s['start']) >= EXPIRE:
        s['incident'] = 'LOST'
    elif s['consecutive'] >= 2:
        s['incident'] = '' if s['status'] == 'OK' else s['status']
    if s['incident'] and not s['notified']:
        return 'alarm'
    if not s['incident'] and s['notified']:
        return 'recovery'
    s.update(attempts=0, retry=0)
    return None


def deliver(s, event, now, send):
    if not event or now < s['retry']:
        return
    # Retry definite failures with bounded backoff. One sustained incident = one alert.
    try:
        send(event, s, now)
    except Exception as exc:
        s['attempts'] = min(s['attempts'] + 1, 7)
        s['retry'] = now + min(900, 30 * 2**(s['attempts']-1))
        print('delivery-failed',type(exc).__name__, 'retry_at',s['retry'], flush=True)
        return
    s.update(notified=s['incident'], attempts=0, retry=0, last_mail=now)
    print('smtp-accepted', event, flush=True)


def report_slot(now):
    """Return the most recent scheduled start, in the Beijing-time send window."""
    local = datetime.fromtimestamp(now, tz=BEIJING)
    if local.hour not in REPORT_HOURS:
        return 0
    slot = int(local.replace(minute=0, second=0, microsecond=0).timestamp())
    return slot if now-slot < REPORT_GRACE else 0


def regular(s, event, now, send, save):
    slot = report_slot(now)
    if not slot or s.get('report_slot', 0) >= slot:
        return
    if event or s['incident'] or s['notified'] or s['status'] != 'OK' or s['last_mail'] >= slot:
        # During an incident the alarm/recovery takes precedence over a normal report.
        s.update(report_slot=slot, report_state='skipped')
        return
    if s['consecutive'] < 2 or not (0 <= now-s['last'] <= 90 and -90 <= now-s['last_sent'] <= 120):
        return
    if now < s.get('report_retry', 0):
        return
    # Reserve before SMTP. If acceptance is uncertain, do not submit a duplicate.
    previous = s.get('report_slot', 0)
    s.update(report_slot=slot, report_state='sending', report_retry=0)
    save(s)
    try:
        send('normal', s, now)
    except (smtplib.SMTPResponseException, smtplib.SMTPRecipientsRefused,
            ConnectionRefusedError, sqlite3.OperationalError) as exc:
        s.update(report_slot=previous, report_state='rejected', report_retry=now+120)
        print('report-rejected', type(exc).__name__, flush=True)
    except Exception as exc:
        s['report_state'] = 'unknown'
        print('report-uncertain', type(exc).__name__, flush=True)
    else:
        s.update(report_state='accepted', last_report_mail=now)
        print('smtp-accepted normal', flush=True)


def read_mail():
    # Read only the two operator settings at send time. Never export credentials.
    with closing(sqlite3.connect(DB.as_uri() + '?mode=ro', uri=True, timeout=3)) as c:
        c.execute('PRAGMA query_only=ON')
        settings = dict(c.execute("SELECT key,value_json FROM settings WHERE key IN ('smtp_config','notification_center_config')"))
    smtp = json.loads(settings['smtp_config'])
    channel = json.loads(settings['notification_center_config'])['channels']['email']
    recipients = list(dict.fromkeys(a.strip() for a in channel['recipients'] if a.strip()))
    # Fail closed if the approved single merchant recipient has changed to a group.
    if not smtp['enabled'] or not channel['enabled'] or len(recipients) != 1:
        raise ValueError('mail channel or recipient count')
    if not (smtp.get('use_ssl') or smtp.get('use_tls')):
        raise ValueError('TLS required')
    for addr in [smtp['from'], *recipients]:
        if not re.fullmatch(r'[^@\s,;<>\x00-\x1f]+@[^@\s,;<>\x00-\x1f]+', addr):
            raise ValueError('invalid mail address')
    return smtp, recipients[0]


def localtime(ts):
    return datetime.fromtimestamp(ts, tz=BEIJING).strftime('%Y-%m-%d %H:%M:%S') if ts else '暂无'


def render(kind, s, now):
    label = {'alarm':'异常', 'recovery':'已恢复', 'test':'告警测试', 'normal':'运行正常'}[kind]
    reason = s['incident'] if kind == 'alarm' else 'OK'
    body = [
        '支付宝监测程序巡检' + ' · ' + label, '',
        '检查时间（北京时间） ' + localtime(now),
        '最近一次有效报告 ' + localtime(s['last']),
        REASONS[reason]
    ]
    if kind == 'test':
        body += ['', '这是一封部署测试邮件，无需付款或处理订单。']
    if kind == 'recovery':
        body += ['', '已连续收到两次正常报告。']
    body += ['', '本巡检仅检查 Windows 进程和窗口响应。收款账号登录状态、支付匹配、商城回调及发货需另行核实。']
    return '【卡网' + label + '】支付宝监测程序巡检', '\n'.join(body)


def mail(kind, s, now):
    settings, recipient = read_mail()
    subject, body = render(kind,s,now)
    msg = email.message.EmailMessage()
    msg['Subject'] = subject
    msg['From'] = email.utils.formataddr(('卡网运行监测', settings['from']))
    msg['To'] = recipient
    msg['Date'] = email.utils.formatdate(now, localtime=False)
    msg['Message-ID'] = email.utils.make_msgid(domain=settings['from'].split('@')[1])
    msg.set_content(body, charset='utf-8')
    tls = ssl.create_default_context()
    host, port = settings['host'], int(settings['port'])
    conn = (smtplib.SMTP_SSL(host, port, timeout=8, context=tls) if settings.get('use_ssl')
            else smtplib.SMTP(host, port, timeout=8))
    try:
        if not settings.get('use_ssl'):
            conn.starttls(context=tls)
        conn.login(settings['username'],settings['password'])
        if conn.send_message(msg, from_addr=settings['from'], to_addrs=[recipient]):
            raise ValueError('recipient rejected')
    finally:
        # A QUIT error after DATA acceptance must not trigger another message.
        conn.close()


def persist(s):
    tmp = STATE.with_suffix('.new')
    with tmp.open('w',encoding='utf-8') as f:
        json.dump(s,f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, STATE)


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('action',choices=['tick','test','status'])
    action=parser.parse_args().action
    os.umask(0o077)
    now=int(time.time())
    armed = Path('/etc/cardnet-xrwatch/armed').is_file()
    import fcntl
    with (BASE / 'lock').open('a') as lock:
        fcntl.flock(lock.fileno(),fcntl.LOCK_EX | fcntl.LOCK_NB)
        s=json.loads(STATE.read_text()) if STATE.exists() else fresh(now)
        if action=='status':
            print(json.dumps(dict(s,armed=armed,age=now-s['last'] if s['last'] else None)))
            return
        key=(Path(os.environ['CREDENTIALS_DIRECTORY']) / 'watch.key').read_bytes()
        if len(key)!=32:
            raise ValueError('invalid key')
        event=advance(s,samples(key,now),now)
        if action=='test':
            if s['status']!='OK' or s['consecutive']<2 or now-s['last']>125 or s['incident']:
                raise RuntimeError('no healthy baseline')
            read_mail()
            with (BASE/'test-sent').open('x') as once:
                once.write('started\n')
            mail('test',s,now)
            (BASE/'test-sent').write_text('smtp-accepted\n')
            print('smtp-accepted test',flush=True)
            return
        if armed:
            deliver(s,event,now,mail)
            regular(s,event,now,mail,persist)
        persist(s)
        if s['attempts']:
            sys.exit(2)


if __name__ == '__main__':
    try:
        main()
    except Exception as exc:
        print('watch-failed',type(exc).__name__,file=sys.stderr)
        sys.exit(1)
