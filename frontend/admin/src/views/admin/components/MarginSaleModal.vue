<script setup lang="ts">
import { computed, ref, onMounted, watch } from 'vue'
import { useNow } from '@vueuse/core'
import { Clock3, Percent, JapaneseYen } from 'lucide-vue-next'
import { Dialog, DialogScrollContent, DialogTitle } from '@/components/ui/dialog'
import { adminAPI } from '@/api/admin'
import type { AdminProduct, AdminMemberLevelPrice, AdminPromotion } from '@/api/types'
import { getLocalizedText } from '@/utils/format'
import { getFirstImageUrl } from '@/utils/image'
import { notifySuccess } from '@/utils/notify'

import {
  marginRate, marginFixed, legacyPrice, marginPreview, marginFraction,
  cents, moneyText, beijingTime, saleStatus, skuCost, type SaleMode,
} from '@/utils/marginSale'

const props = defineProps<{ productId: number; sale?: AdminPromotion; currency: string; canReadLevels: boolean }>()
const emit = defineEmits<{ saved: []; close: [] }>()
const product = ref<AdminProduct>()
const levels = ref<AdminMemberLevelPrice[]>([])
const selected = ref(0)
const error = ref('')
const busy = ref(false)
const stopping = ref(false)
const clock = useNow({ interval: 1000 })
const start = ref(beijingTime(props.sale?.starts_at || Date.now()))
const end = ref(beijingTime(props.sale?.ends_at || (Date.now() + 86400000)))
const mode = ref<SaleMode>(props.sale && props.sale.type !== marginRate ? marginFixed : marginRate)
const isRate = computed(() => mode.value === marginRate)
const drafts = ref({
  [marginRate]: props.sale?.type === marginRate ? String(Number(props.sale.value)) : '',
  [marginFixed]: props.sale?.type === marginFixed ? moneyText(cents(props.sale.value)) : '',
})
const legacyValue = props.sale?.type === legacyPrice ? cents(props.sale.value) : 0
const editedReduction = ref(false)
const keepLegacy = computed(() => !isRate.value && legacyValue > 0 && !editedReduction.value)
const kind = computed(() => keepLegacy.value ? legacyPrice : mode.value)
const example = ref(['', '', ''])
const picked = ref(0)
const labels = ['普通客户', '等级会员', '个人专属']
const symbol = computed(() => props.currency === 'CNY' ? '¥' : props.currency + ' ')
const skus = computed(() => (product.value?.skus || []).filter(row => row.is_active))
const sku = computed(() => skus.value[selected.value])
const retail = computed(() => cents(sku.value?.price_amount))
const cost = computed(() => skuCost(product.value, selected.value))
// A date-only edit of a legacy offer must keep its per-product target price,
// including when its SKUs have different retail prices.
const offer = computed({
  get: () => keepLegacy.value ? moneyText(retail.value - legacyValue) : drafts.value[mode.value],
  set: (input: string) => {
    if (!isRate.value) editedReduction.value = true
    drafts.value[mode.value] = input
    error.value = ''
  },
})
const saleValue = computed(() => keepLegacy.value ? legacyValue : cents(offer.value))
const share = computed(() => marginFraction(retail.value, cost.value, saleValue.value, kind.value))
const fieldName = computed(() => isRate.value ? '毛利折扣' : '公开降价金额')
const rows = computed(() => labels.map((label, index) => {
  const regular = index ? cents(example.value[index]) : retail.value
  const quote = marginPreview(retail.value, cost.value, saleValue.value, regular, kind.value)
  return { label, regular, quote }
}))
const publicPrice = computed(() => rows.value[0]?.quote?.price)
const preview = computed(() => rows.value[picked.value]!)
const inputIssue = computed(() => {
  if (cost.value <= 0 || retail.value - cost.value <= 1) return '请核对该规格的成本和售价，需留出降价空间及至少 0.01 元毛利。'
  if (isRate.value && (!saleValue.value || saleValue.value >= 1000)) return '折扣须大于 0 且小于 10，最多保留两位小数。'
  if (!publicPrice.value) return '公开价降幅须大于 0 且小于 ' + symbol.value + moneyText(retail.value - cost.value) + '，最多保留两位小数。'
  return ''
})
const trialIssue = computed(() => {
  const tier = cents(example.value[1])
  if (tier > retail.value) return '等级会员试算价不能超过公开原价。'
  if (example.value.slice(1).some(v => v && cents(v) <= cost.value)) return '试算单价须高于本规格成本，最多保留两位小数。'
  return ''
})
watch([mode, selected, start, end], () => { error.value = '' })
const until = computed(() => Date.parse(end.value + ':00+08:00'))
const activeState = computed(() => props.sale && saleStatus(props.sale, clock.value.getTime()))
const countdown = computed(() => {
  const seconds = Math.ceil((until.value - clock.value.getTime()) / 1000)
  if (!(seconds > 0)) return '已结束'
  const parts = [Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60, seconds % 60]
  return (seconds >= 86400 ? Math.floor(seconds / 86400) + '天 ' : '') + parts.map(v => String(v).padStart(2, '0')).join(':')
})

onMounted(async () => {
  try {
    const [item, rates] = await Promise.all([
      adminAPI.getProduct(props.productId),
      props.canReadLevels ? adminAPI.getMemberLevelPrices(props.productId) : null,
    ])
    levels.value = rates?.data.data || []
    product.value = item.data.data
    if (!skus.value.length) error.value = '商品没有启用的规格。'
  } catch (e) {
    error.value = e instanceof Error ? e.message : '商品价格加载失败。'
  }
})
watch(sku, item => {
  const rates = levels.value.filter(p => !p.sku_id || p.sku_id === item?.id)
  const valid = rates.filter(p => p.sku_id || !rates.some(s => s.sku_id && s.member_level_id === p.member_level_id))
    .map(p => cents(p.price_amount)).filter(price => price > 0 && price < retail.value)
  example.value = ['', valid.length ? moneyText(Math.min(...valid)) : '', '']
  picked.value = valid.length ? 1 : 0
})
function timestamp(input: string, original?: string) {
  return original && input === beijingTime(original) ? original : input + ':00+08:00'
}
async function save(stop = false) {
  if (busy.value) return
  error.value = ''
  const existing = props.sale
  if (stop) {
    if (!existing || !stopping.value) return
  } else {
    if (stopping.value || !skus.value.length) return
    if (inputIssue.value || trialIssue.value) return
    const invalid = skus.value.findIndex((s, i) =>
      !marginPreview(cents(s.price_amount), skuCost(product.value, i), saleValue.value, cents(s.price_amount), kind.value))
    if (invalid >= 0) {
      selected.value = invalid
      error.value = '所选促销规则不适用于此规格，请核对成本和售价。'
      return
    }
    if (!start.value || !end.value || start.value >= end.value || !(until.value > Date.now())) {
      error.value = '结束时间须晚于开始时间和当前时间。'
      return
    }
  }
  busy.value = true
  try {
    const payload = stop && existing ? {
      name: existing.name, value: Number(existing.value), starts_at: existing.starts_at, ends_at: existing.ends_at,
    } : {
      name: existing?.name || '定价促销 #' + props.productId, value: saleValue.value / 100,
      starts_at: timestamp(start.value, existing?.starts_at), ends_at: timestamp(end.value, existing?.ends_at),
    }
    const request = { ...payload, type: stop && existing ? existing.type : kind.value, scope_ref_id: props.productId, is_active: !stop, min_amount: 0 }
    if (existing) await adminAPI.updatePromotion(existing.id, request)
    else await adminAPI.createPromotion(request)
    notifySuccess(stop ? '已停止促销' : '已保存定价促销')
    emit('saved')
    emit('close')
  } catch (e) {
    error.value = e instanceof Error ? e.message : '保存失败，请核对活动时间和价格。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Dialog :open="true" @update:open="val => { if (!val && !busy) emit('close') }">
    <DialogScrollContent class="q-setting !block !w-[calc(100vw-1.25rem)] !max-w-[540px] !my-3" @interact-outside.prevent>
      <header>
        <DialogTitle>定价促销</DialogTitle>
        <span v-if="sale" class="q-state" :class="{ 'q-next': activeState === '待开始' }">{{ activeState }}</span>
      </header>
      <form @submit.prevent="save()">
        <template v-if="product && sku">
          <div class="q-product">
            <img v-if="getFirstImageUrl(product.images)" :src="getFirstImageUrl(product.images)" alt="">
            <div>
              <b>{{ getLocalizedText(product.title) }}</b>
              <p>商品 #{{ productId }}　·　
                <select v-if="skus.length > 1" v-model="selected" aria-label="预览规格">
                  <option v-for="(s, i) in skus" :key="s.id" :value="i">{{ s.sku_code }}</option>
                </select>
                <span v-else>默认规格</span>
              </p>
            </div>
          </div>
          <div class="q-choice">
            <b>促销方式</b>
            <div role="group" aria-label="促销方式">
              <button type="button" :aria-pressed="isRate" @click="mode = marginRate"><Percent />毛利打折</button>
              <button type="button" :aria-pressed="!isRate" @click="mode = marginFixed"><JapaneseYen />定额降价</button>
            </div>
          </div>
          <div class="q-cols q-public">
            <label>公开原价<div class="q-input">{{ symbol }}<input :value="moneyText(retail)" readonly></div></label>
            <label>本规格成本<div class="q-input">{{ symbol }}<input :value="moneyText(cost)" readonly></div></label>
            <label class="q-rule">{{ fieldName }} <span>*</span>
              <div class="q-input">
                <span v-if="!isRate">{{ symbol }}</span>
                <input v-model="offer" inputmode="decimal" :aria-label="fieldName" :aria-invalid="!!offer && !!inputIssue"
                  :placeholder="isRate ? '如 5' : '输入金额'" required autocomplete="off">
                <span v-if="isRate">折</span>
              </div>
            </label>
          </div>
          <div class="q-public-result">
            <div>公开促销价 <strong>{{ publicPrice ? symbol + moneyText(publicPrice) : '—' }}</strong></div>
            <span v-if="isRate">{{ publicPrice ? '各客户保留自己原毛利的 ' + share : '例如 5 折，保留原毛利的 50%' }}</span>
            <span v-else>只对公开价定额降价，其他客户按毛利比例换算</span>
          </div>
          <p v-if="keepLegacy" class="q-help">原活动按公开成交价保存。修改降价金额后，各规格将按新的降幅计算。</p>
          <p v-else-if="skus.length > 1" class="q-help">所有启用规格共用{{ fieldName }}，各按自身售价和成本计算。</p>
          <div class="q-profit">
            <div class="q-profit-title"><b>客户价格试算</b><span class="q-share">{{ publicPrice ? '保留原毛利的 ' + share : '等待试算' }}</span></div>
            <div class="q-matrix">
              <div class="q-line"><span>客户类型</span><span>平时单价</span><span>优惠金额</span><span>促销价</span><span>剩余毛利</span></div>
              <div v-for="(row, index) in rows" :key="index" class="q-line" :class="{picked: picked === index}" @click="picked = index">
                <button type="button" :aria-pressed="picked === index" @click="picked = index">{{ row.label }}</button>
                <input v-if="index" v-model="example[index]" inputmode="decimal" :aria-label="row.label + '价'" placeholder="输入试算" @focus="picked = index">
                <span v-else>{{ moneyText(retail) }}</span>
                <span>{{ row.quote ? ((row.regular - row.quote.price) / 100).toFixed(2) : '—' }}</span>
                <b>{{ row.quote ? moneyText(row.quote.price) : '—' }}</b>
                <span>{{ row.quote ? moneyText(row.quote.profit) : '—' }}</span>
              </div>
            </div>
            <p class="q-caption">会员价和个人价仅供试算，单价截到分。保存时核对成本和渠道费。</p>
          </div>
          <div class="q-time">活动时间 <small>北京时间</small></div>
          <div class="q-cols q-dates">
            <label>开始时间<div class="q-input"><input v-model="start" aria-label="开始时间" type="datetime-local" required></div></label>
            <label>结束时间 <span>*</span><div class="q-input"><input v-model="end" aria-label="结束时间" type="datetime-local" required></div></label>
          </div>
          <div v-if="!trialIssue && preview.quote && preview.regular > preview.quote.price" class="q-sample">
            <div class="q-sample-header">
              <span class="q-hot"><svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 23C5 23 2.2 17 4.4 11.7Q5.4 9.1 8 7.2Q7.6 10.8 9.4 11.3C13.5 7 11.2 1.3 11.2 1.3Q18.4 4.5 18.6 12.4Q20 12.3 20.5 9.4C24.6 18 18.4 23 12 23Z"/><path d="M12 22C8 22 7.4 17.7 10.6 15Q10.5 17 12.3 17Q14.9 14.1 13.6 11.7C19.4 17.8 15.8 22 12 22Z" fill="#ffb534"/></svg><b>HOT SALE</b></span>
              <span class="q-clock"><Clock3 />距结束 <span class="q-count"><template v-for="(part,index) in countdown.split(':')" :key="index"><span v-if="index">:</span><b>{{ part }}</b></template></span></span>
            </div>
            <div class="q-offer-price">
              <span class="q-preview-name">{{ preview.label }}</span>
              <strong>{{ symbol }}{{ moneyText(preview.quote.price) }}</strong>
              <del>{{ symbol }}{{ moneyText(preview.regular) }}</del>
              <span class="q-saved">省 {{ symbol }}{{ moneyText(preview.regular - preview.quote.price) }}</span>
            </div>
          </div>
          <p v-else-if="preview.quote && preview.regular === preview.quote.price" class="q-help">只剩一分毛利，保留该客户原价，不显示促销标识。</p>
          <p class="q-help">促销不叠加批发价或优惠券。活动结束后恢复各自平时单价，已生成订单金额不变。</p>
          <p v-if="!stopping && !error && ((offer && inputIssue) || trialIssue)" class="mt-3 text-sm text-red-700" role="alert">{{ inputIssue || trialIssue }}</p>
        </template>
        <p v-else-if="!error">正在加载价格…</p>
        <p v-if="error" role="alert" class="mt-3 text-sm text-red-700">{{ error }}</p>
        <template v-if="stopping">
          <p class="mt-3 text-sm text-red-700" role="alert">确认停止本次促销？新订单将恢复平时单价。</p>
          <footer>
            <button type="button" class="ml-auto" :disabled="busy" @click="stopping = false">返回</button>
            <button type="button" class="bg-red-700 text-white" :disabled="busy" @click="save(true)">停止促销</button>
          </footer>
        </template>
        <footer v-else>
          <button v-if="sale" type="button" class="q-end" :disabled="busy" @click="stopping = true">{{ activeState === '待开始' ? '取消活动' : '提前结束' }}</button>
          <button type="button" class="q-cancel ml-auto" :disabled="busy" @click="emit('close')">取消</button>
          <button type="submit" class="q-save" :disabled="busy || !sku || !!inputIssue || !!trialIssue">保存促销</button>
        </footer>
      </form>
    </DialogScrollContent>
  </Dialog>
</template>
