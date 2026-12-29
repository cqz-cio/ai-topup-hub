// Shared by the channel traffic report and the standalone administration build.
type Sales = {
  orders: number, payers: number, gross_cents: number, refund_cents: number, net_cents: number
}
type Attribution = Sales & {
  placement: string, visitors: number, registered: number, viewed: number, mature: number, mature_paid: number
}
export type Report = {
  from: number, until_exclusive: number, coverage_since: number, as_of: number,
  account_signups: number, accounts: Sales, total: Attribution, rows: Attribution[]
}
type Request = (params: Record<string, string>) => Promise<{ data: { data?: unknown } }>
const day = 86_400_000

export function xPeriod(days: number, now = new Date()) {
  const iso = (offset: number) => new Date(now.valueOf() + 28_800_000 + offset * day).toISOString().slice(0, 10)
  return { from: iso(days < 0 ? -1 : 1 - days), to: iso(days < 0 ? -1 : 0) }
}
const int = (n: unknown) => Number.isSafeInteger(n) && (n as number) >= 0
function sales(s?: Sales) {
  return s && [s.payers, s.orders, s.gross_cents, s.net_cents, s.refund_cents].every(int)
    && s.payers <= s.orders && s.net_cents + s.refund_cents === s.gross_cents
}
function attribution(a?: Attribution) {
  return a && sales(a) && [a.visitors, a.registered, a.viewed, a.mature, a.mature_paid].every(int)
    && a.viewed <= a.registered && a.payers <= a.registered && a.mature <= a.registered
    && a.mature_paid <= Math.min(a.mature, a.payers)
}
// A missing report or a generic overview (e.g. after rollback) must never look like zero sales.
export function parseXReport(value: unknown, from: string, to: string): Report {
  const r = value as Report
  const date = (v: string) => Date.parse(v + 'T00:00:00+08:00')
  if (!r || !int(r.as_of) || !int(r.coverage_since) || !int(r.account_signups)
    || r.from * 1000 !== date(from) || r.until_exclusive * 1000 !== date(to) + day
    || !sales(r.accounts) || !attribution(r.total) || r.total.placement !== 'total'
    || !Array.isArray(r.rows) || !r.rows.every(a => attribution(a) && /^(bio|pinned|p(0[1-9]|[1-9][0-9])|unmarked)$/.test(a.placement))) {
    throw new Error('Incomplete X report')
  }
  return r
}
export function xRate(a: Pick<Attribution, 'mature_paid' | 'mature'>) {
  return a.mature ? (100 * a.mature_paid / a.mature).toFixed(1) + '%' : '—'
}
export function xMoney(cents: number) {
  return '¥' + (cents / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}
export function xCoverage(r: Pick<Report, 'from' | 'until_exclusive' | 'coverage_since'>) {
  if (r.until_exclusive <= r.coverage_since) return 'none'
  return r.from < r.coverage_since ? 'partial' : 'full'
}
function timeOf(n: number) {
  return new Date(n * 1000 + 28_800_000).toISOString().replace('T', ' ').slice(0, 16)
}

export function createXReport(define: typeof import('vue').defineComponent, h: typeof import('vue').h, request: Request) {
  return define({
    name: 'XConversionReport',
    props: {
      fromDay: { type: String, required: true },
      toDay: { type: String, required: true },
      revision: { type: Number, required: true },
      locale: { type: String, default: 'zh-CN' },
    },
    data: () => ({ data: null as Report | null, failed: false, sequence: 0, expanded: false }),
    watch: {
      revision: { immediate: true, handler() { if (this.revision > 0) void this.loadReport() } },
    },
    beforeUnmount() { this.sequence++ },
    methods: {
      async loadReport() {
        const seq = ++this.sequence
        const from = this.fromDay
        const to = this.toDay
        this.data = null
        this.failed = false
        try {
          const response = await request({ report: 'x-conversions', from, to })
          if (seq === this.sequence) this.data = parseXReport(response.data.data, from, to)
        } catch {
          if (seq === this.sequence) this.failed = true
        }
      },
    },
    render() {
      const t = (cn: string, tw: string, en: string) => this.locale === 'en-US' ? en : this.locale === 'zh-TW' ? tw : cn
      const title = t('X 推广转化', 'X 推廣轉換', 'X invite conversions')
      const region = { class: 'qzx-report', 'aria-label': title }
      const r = this.data
      if (!r) return h('section', region, [
        h('strong', null, title), h('span', { class: 'qzx-state', role: 'status' },
          this.failed ? t('统计暂不可用', '統計暫不可用', 'Report unavailable') : t('读取中…', '讀取中…', 'Loading…')),
        this.failed ? h('button', { type: 'button', onClick: this.loadReport }, t('重试', '重試', 'Retry')) : null,
      ])
      const scope = xCoverage(r)
      const tracked = scope !== 'none'
      const visitors = t('到达注册页', '到達註冊頁', 'Arrivals')
      const signup = t('成功注册', '成功註冊', 'Signups')
      const views = t('查看商品', '查看商品', 'Viewed item')
      const payers = t('付款人数', '付款人數', 'Buyers')
      const orders = t('付款主单', '付款主單', 'Paid orders')
      const amount = t('商品成交额', '商品成交額', 'Gross')
      const refund = t('已退款', '已退款', 'Refunded')
      const net = t('净成交额', '淨成交額', 'Net sales')
      const rate = t('7 日首付率', '7 日首付率', '7-day rate')
      const mature = t('已满 7 天', '已滿 7 天', 'Mature')
      const slot = (s: string) => {
        if (s === 'total') return t('合计', '合計', 'Total')
        if (s === 'bio') return t('主页简介', '主頁簡介', 'Profile bio')
        if (s === 'pinned') return t('置顶帖', '置頂貼文', 'Pinned post')
        if (s === 'unmarked') return t('未标记', '未標記', 'Untagged')
        return t('帖子 ', '貼文 ', 'Post ') + s
      }
      const metric = (label: string, value: string | number, highlight = false) =>
        h('div', { class: highlight ? 'qzx-key' : '' }, [h('dt', null, label), h('dd', null, String(value))])
      const header = h('div', { class: 'qzx-head' }, [
        h('div', { class: 'qzx-label' }, [
          h('h2', null, title),
          h('span', null, t('独立统计 · 仅跟随日期', '獨立統計 · 僅跟隨日期', 'Independent · date filter only')),
        ]),
        h('button', {
          'aria-expanded': this.expanded, type: 'button', onClick: () => { this.expanded = !this.expanded },
        }, this.expanded ? t('收起明细', '收起明細', 'Hide details') : t('查看明细', '查看明細', 'View details')),
      ])
      const a = r.accounts
      const f = r.total
      const summary = h('div', { class: 'qzx-rollup' }, [
        h('strong', null, t('全部 X 客户（含老客）', '全部 X 客戶（含老客）', 'All X accounts, including returning buyers')),
        ...[[t('新注册', '新註冊', 'New'), r.account_signups], [payers, a.payers], [orders, a.orders], [net, xMoney(a.net_cents)]].map(([k, v]) =>
          h('span', null, [String(k) + ' ', h('b', null, String(v))])),
      ])
      const stats = tracked ? h('dl', { class: 'qzx-metrics' }, [
        metric(visitors, f.visitors), metric(signup, f.registered), metric(views, f.viewed), metric(payers, f.payers),
        metric(rate, xRate(f)), metric(net, xMoney(f.net_cents), true),
      ]) : null
      const info = scope === 'full' ? null : h('p', { class: 'qzx-note' }, [
        t('入口明细自 ', '入口明細自 ', 'Entry coverage starts '), timeOf(r.coverage_since),
        t('（北京时间）起，之前的来源不回填。', '（北京時間）起，之前的來源不回填。', ' (UTC+8). No historical attribution.'),
      ])
      const wait = tracked && !f.mature ? h('p', { class: 'qzx-note' }, t(
        '暂无满 7 天的注册样本。查看首付率可选「近 30 天」或更早的注册日期。',
        '暫無滿 7 天的註冊樣本。查看首付率可選「近 30 天」或更早的註冊日期。',
        'No signups have completed 7 days. Try the last 30 days or earlier signup dates.')) : null
      if (!this.expanded) return h('section', region, [header, stats, info, summary])
      const headers = [t('位置', '位置', 'Placement'), visitors, signup, views, payers, orders, amount, refund, net, mature, rate]
      const detail = (x: Attribution) => h('tr', { key: x.placement }, [
        h('th', { scope: 'row' }, slot(x.placement)),
        ...[x.visitors, x.registered, x.viewed, x.payers, x.orders, xMoney(x.gross_cents),
          xMoney(x.refund_cents), xMoney(x.net_cents), x.mature, xRate(x)].map((v, i) => h('td', { title: headers[i + 1] }, String(v))),
      ])
      const list = tracked ? h('div', { class: 'qzx-table', tabindex: 0, role: 'region', 'aria-label': title }, [
        h('table', null, [
          h('thead', null, [h('tr', null, headers.map(k => h('th', { scope: 'col' }, k)))]),
          h('tbody', null, r.rows.map(detail)), h('tfoot', null, [detail(f)]),
        ]),
      ]) : null
      return h('section', region, [
        header, stats, info, wait, list,
        tracked && !r.rows.length ? h('p', { class: 'qzx-note' }, t('这段时间还没有可归因的入口记录。', '這段時間尚無可歸因的入口記錄。', 'No attributable invite activity in this period.')) : null,
        summary, h('div', { class: 'qzx-details' }, [
          h('p', null, t('全部 X 客户按所选日期统计注册和付款。', '全部 X 客戶按所選日期統計註冊和付款。', 'All X accounts by signup or payment date. ')
            + amount + ' ' + xMoney(a.gross_cents) + ' · ' + refund + ' ' + xMoney(a.refund_cents) + ' · ' + net + ' ' + xMoney(a.net_cents)),
          h('p', null, t(
            '到达按访问日期统计，30 分钟内同一浏览器去重。位置取注册前最后一次有效邀请，转发沿用原标记。跨位置合计去重。',
            '到達按訪問日期統計，30 分鐘內同一瀏覽器去重。位置取註冊前最後一次有效邀請，轉發沿用原標記。跨位置合計去重。',
            'Arrivals count by visit date, deduplicated across placements in a 30-minute browser session. The last verified invite before signup gets credit. Forwarded links keep their tag.')),
          h('p', null, t(
            '入口转化按注册日期分组，跟踪注册后 7 天内的商品浏览和付款。首付率仅计算已满 7 天的账号，没有样本显示 —。净成交额已扣退款，不含钱包充值、支付手续费和重复子单。',
            '入口轉換按註冊日期分組，追蹤註冊後 7 天內的商品瀏覽和付款。首付率僅計算已滿 7 天的帳號，沒有樣本顯示 —。淨成交額已扣退款，不含錢包儲值、支付手續費和重複子單。',
            'Views and purchases use a 7-day window from signup. The rate only includes signups aged 7 days or more. Net sales deduct refunds and exclude wallet top-ups, payment fees and child orders.')),
          h('p', null, t(
            '在原邀请链接末尾添加 ?utm_content=bio（主页简介）、?utm_content=pinned（置顶帖）或 ?utm_content=p01（帖子 p01 至 p99）。不加标记的链接仍可用。',
            '在原邀請連結末尾加上 ?utm_content=bio（主頁簡介）、?utm_content=pinned（置頂貼文）或 ?utm_content=p01（貼文 p01 至 p99）。原連結仍可用。',
            'Add ?utm_content=bio, ?utm_content=pinned or ?utm_content=p01 (p01–p99) to the existing invitation link. Untagged links still work.')),
          h('p', null, t('统计截至 ', '統計截至 ', 'As of ') + timeOf(r.as_of) + ' (UTC+8)'),
        ]),
      ])
    },
  })
}
