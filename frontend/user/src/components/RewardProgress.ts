import { defineComponent, createVNode as el } from 'vue'
import { useI18n } from 'vue-i18n'
import { userApi } from '../api/client'
import './rewardProgress.css'

type Offer = { minimum: number, face: number, base: number, bonus: number }
type Ticket = { minimum: number, face: number, until: string }
type Progress = {
  eligible: boolean, period: string, spend: number, streak: number,
  mode: 'existing_only' | 'first' | 'monthly' | 'issuing' | 'issued' | 'revoked',
  offer: Offer | null, next: Offer | null, goal: number, remaining: number, available: Ticket[]
}

function amount(cents: number) {
  return '¥' + (cents / 100).toFixed(cents % 100 ? 2 : 0)
}
function giftIcon() {
  return el('svg', { viewBox:'0 0 24 24', width:19, height:19, fill:'none', stroke:'currentColor', 'stroke-linecap':'round', 'stroke-linejoin':'round', 'stroke-width':1.75, 'aria-hidden':true }, [
    el('rect', { x:3,y:8,width:18,height:4,rx:1.4 }),
    el('path', { d:'M5 12v8h14v-8M12 8v12M12 8C7 8 6 7 6 5a2.3 2.3 0 0 1 4.2-1.3L12 8Zm0 0c5 0 6-1 6-3a2.3 2.3 0 0 0-4.2-1.3L12 8Z' })
  ])
}
export default defineComponent({
  name: 'RewardProgress',
  setup() {
    const { locale } = useI18n()
    return { locale }
  },
  data() {
    return { progress: null as Progress | null, failed: false, busy: false, last:0, version:0 }
  },
  mounted() {
    void this.load()
    document.addEventListener('visibilitychange', this.resume)
    window.addEventListener('pageshow', this.resume)
  },
  beforeUnmount() {
    this.version++
    document.removeEventListener('visibilitychange',this.resume)
    window.removeEventListener('pageshow', this.resume)
  },
  methods: {
    resume() {
      if (!document.hidden && Date.now() - this.last > 15000) void this.load()
    },
    async load() {
      if (this.busy) return
      const id = ++this.version
      this.busy = true
      try {
        const {data} = await userApi.get('/me/rewards',{silentBusinessError:true,cache:'no-store'})
        if (id !== this.version) return
        this.progress = data.data
        this.failed = false
        this.last = Date.now()
      } catch {
        if (id === this.version) this.failed = true
      } finally { this.busy = false }
    }
  },
  render() {
    const p = this.progress
    const en = this.locale === 'en-US'
    const tr = (cn:string,tw:string,eng:string) => en ? eng : this.locale === 'zh-TW' ? tw : cn
    const title = tr('会员回购奖励','會員回購獎勵','Member rewards')
    if (this.failed) return el('div',{class:'rp45 rp45-error'},[
      tr('回购进度暂时无法加载','回購進度暫時無法載入','Rewards unavailable'),
      el('button',{type:'button',disabled:this.busy,onClick:this.load},tr('重试','重試','Retry'))
    ])
    const existing = p?.mode === 'existing_only'
    if (!p?.eligible && !(existing && p.available?.length)) return null
    const value = (o:Offer | Ticket) => en ? amount(o.face)+' off '+amount(o.minimum) : '满 '+amount(o.minimum)+' 减 '+amount(o.face)
    const coupon = (o:Offer | Ticket) => this.locale === 'zh-TW' ? value(o).replace('满','滿').replace('减','減') : value(o)
    const next = p.next
    const issued = p.mode==='issued', first=p.mode==='first', waiting=p.mode==='issuing'
    const projected = p.offer && p.mode==='monthly'
    const heading = first ? tr('首购回购券','首購回購券','First purchase') :
      issued ? tr('本月已发首购券','本月已發首購券','First reward issued') :
      waiting ? tr('首购券发放中','首購券發放中','Issuing first reward') :
      p.mode==='revoked' ? tr('本月奖励已撤销','本月獎勵已撤銷','Reward revoked') :
      projected ? tr('预计下月 1 日发放','預計下月 1 日發放','Expected on the 1st') :
      tr('下一档奖励','下一檔獎勵','Next reward')
    const card = p.offer || next
    const streak = p.streak
    const info = issued || waiting ? tr('首购当月不重复发月度券','首購當月不重複發月度券','No extra monthly coupon for this month') :
      first ? tr('首单满 ¥50，交付后发券','首單滿 ¥50，交付後發券','Spend ¥50 on your first order to qualify') :
      p.mode==='revoked' ? tr('退款后未达到原奖励条件','退款後未達到原獎勵條件','Qualifying spend changed after refund') :
      !next ? tr('本月已达最高档','本月已達最高檔','Top tier reached') : ''
    const prog = next ? Math.max(0,Math.min(100,p.spend/p.goal*100)):100
    const spend = tr('本月有效消费','本月有效消費','Eligible spend')
    const gap = !info && next ? [
      tr('再消费 ','再消費 ','Spend '),el('strong',null,amount(p.remaining)),
      p.offer ? tr(' 可升级为 ',' 可升級為 ',' more to unlock ') : tr(' 可获得 ',' 可獲得 ',' more to unlock '),el('strong',null,coupon(next))
    ] : [info]
    return el('section',{class:'rp45','aria-label':title},[
      existing ? null : el('div',{class:'rp45-main'},[
        el('div',{class:'rp45-col'},[
          el('div',{class:'rp45-header'},[
            giftIcon(),el('h2',null,title),
            streak>0 ? el('span',{class:'rp45-streak'},en ? streak+' mo. streak' : tr('连续 ','連續 ','')+streak+tr(' 个月',' 個月','')) : null
          ]),
          el('div',{class:'rp45-spend'},[
            el('span',null,spend),el('b',null,amount(p.spend)),
            next ? el('small',null,'/ '+amount(p.goal)) : null
          ]),
          next || projected ? el('div',{class:'rp45-meter',role:'progressbar','aria-label':spend,'aria-valuemin':0,'aria-valuemax':100,'aria-valuenow':Math.floor(prog)},[
            el('div',{style:{width:prog+'%'}})
          ]) : null,
          el('p',{class:'rp45-hint'},gap)
        ]),
        card ? el('div',{class:'rp45-ticket'},[
          el('span',null,heading),el('b',null,coupon(card)),
          card.bonus>0 ? el('small',null, tr('含连续购买奖励 ','含連續購買獎勵 ','Includes streak bonus ')+amount(card.bonus)) :
            el('small',null,issued ? tr('可用状态见下方','可用狀態見下方','See availability below') : tr('发放后 45 天有效','發放後 45 天有效','Valid for 45 days'))
        ]) : null
      ]),
      el('div',{class:'rp45-foot'},[
        el('div',{class:'rp45-row'},[
          el('b',null,tr('可用回购券','可用回購券','Available coupons')+' ('+p.available.length+')'),
          el('span',null,existing ? tr('未填写优惠码时，符合条件的订单自动抵扣。每单限用一张。','未填寫優惠碼時，符合條件的訂單自動折抵。每筆限用一張。','Applied automatically if eligible and no code entered. One coupon per order.') : tr('符合条件时结算自动抵扣','符合條件時結算自動抵扣','Applied at eligible checkout'))
        ]),
        ...p.available.map((x,i)=>el('div',{class:'rp45-row rp45-coupon',key:i},[
          el('strong',null,coupon(x)),el('time',null,x.until.slice(0,10)+tr(' 到期',' 到期',' expiry'))
        ])),
        existing ? null : el('details',null,[
          el('summary',null,tr('奖励规则','獎勵規則','Reward rules')),
          el('p',null,tr('按北京时间统计当月已交付订单的实付净额，退款后重新计算。2026 年 12 月从 22 日起算。','按北京時間統計當月已交付訂單的實付淨額，退款後重新計算。2026 年 12 月從 22 日起算。','Delivered net spend by payment month (Beijing time), adjusted for refunds. Tracking started Dec 22, 2026.')),
          el('p',null,tr('首购满 ¥50 交付后发券，其他月份累计满 ¥50 次月 1 日起发券。连续购买满 2、3、6、12 个月，分别加 ¥2、¥3、¥5、¥7，取最高档。','首購滿 ¥50 交付後發券，其他月份累計滿 ¥50 次月 1 日起發券。連續購買滿 2、3、6、12 個月，分別加 ¥2、¥3、¥5、¥7，取最高檔。','Earn a coupon on delivery of a first order of ¥50 or more. Other qualifying months earn a coupon from the following 1st. Streaks of 2/3/6/12 months add ¥2/3/5/7. Only the highest applies.')),
          el('p',null,tr('每个消费月最多一张常规券，有效期 45 天。部分商品不参与，每单限用一张，以结算页为准。','每個消費月最多一張常規券，有效期 45 天。部分商品不參與，每單限用一張，以結算頁為準。','One regular award per spend month. Valid for 45 days. One coupon per order. Some products are excluded.'))
        ])
      ])
    ])
  }
})
