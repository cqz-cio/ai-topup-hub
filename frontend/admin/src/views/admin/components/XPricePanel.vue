<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { adminAPI } from '@/api/admin'
import type { AdminProduct } from '@/api/types'
import { useAdminAuthStore } from '@/stores/auth'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import { xAmount, xChanges, xEditorRows, type XPriceCell } from '@/utils/xPricing'

const props = defineProps<{ currency: string }>()
const emit = defineEmits<{ back: [] }>()
const auth = useAdminAuthStore()
const editable = computed(() => props.currency === 'CNY' && auth.hasPermission('PUT:/admin/x-prices'))
type Row = XPriceCell & { title: string; hint: string; retail: string }
const groups = ref<{ id: number; title: string; rows: Row[] }[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const preview = ref(false)
const money = (v: string | number) => '¥' + Number(v).toFixed(2)
const cells = computed(() => groups.value.flatMap(group => group.rows))
const editors = computed(() => groups.value.map(group => ({
  ...group,
  single: group.rows.length === 2,
  inputs: xEditorRows(group.rows),
})))
const dirty = computed(() => cells.value.some(row => xAmount(row.value) !== row.before))
const invalid = computed(() => cells.value.some(row => xAmount(row.value) === null))
const effective = (row: Row, fallback: Row) => {
  const own = xAmount(row.value)
  return own === '' ? xAmount(fallback.value) : own
}
const visible = computed(() => groups.value.flatMap(group => {
  const base = group.rows[0]!
  const skus = group.rows.slice(1)
  const options = skus.flatMap(row => {
    const amount = effective(row, base)
    return amount ? [{ ...row, amount }] : []
  })
  return options.length ? [{ ...group, options }] : []
}))
const canLeave = () => !saving.value && (!dirty.value || window.confirm('外网价还没有保存，确定放弃本次修改？'))
onBeforeRouteLeave(canLeave)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const prices = (await adminAPI.getXPrices()).data.data
    if (!Array.isArray(prices)) throw new Error('外网价格读取失败')
    const saved = new Map<string, string>()
    for (const price of prices) {
      const amount = xAmount(String(price.price_amount))
      if (!amount) throw new Error('已存金额异常，请核对商品价格。')
      saved.set(price.product_id + '/' + price.sku_id, amount)
    }
    const products: AdminProduct[] = []
    let pages = 1
    for (let page = 1; page <= pages; page++) {
      const result = await adminAPI.getProducts({ page, page_size: 100, is_active: true })
      if (!Array.isArray(result.data.data)) throw new Error('商品读取失败')
      products.push(...result.data.data)
      pages = result.data.pagination?.total_page || 1
    }
    groups.value = products.flatMap(product => {
      const skus = (product.skus || []).filter(sku => sku.is_active)
      if (!skus.length) return []
      const title = getLocalizedText(product.title) || product.slug
      function cell(sku: number, label: string, hint: string, amount: string | number): Row {
        const before = saved.get(product.id + '/' + sku) || ''
        return { product_id: product.id, sku_id: sku, title: label, hint, retail: money(amount), before, value: before }
      }
      const base = cell(0, title, '商品默认价', product.price_amount)
      return [{ id: product.id, title, rows: [
        base,
        ...skus.map(sku => {
          if (skus.length === 1) {
            const hint = base.before ? '规格价 · 清空后恢复 ' + money(base.before) : '规格价'
            return cell(sku.id, title, hint, sku.price_amount)
          }
          const label = Object.values(sku.spec_values || {}).join(' · ') || sku.sku_code || '#' + sku.id
          return cell(sku.id, label, title + ' · 规格价', sku.price_amount)
        }),
      ] }]
    })
  } catch (e: any) {
    error.value = e?.message || '无法加载外网价，请重新读取。'
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!editable.value || loading.value || saving.value || invalid.value || !dirty.value) return
  saving.value = true
  error.value = ''
  try {
    await adminAPI.updateXPrices(xChanges(cells.value))
    for (const cell of cells.value) cell.value = cell.before = xAmount(cell.value)!
    notifySuccess('外网价已保存')
  } catch {
    error.value = '保存未确认。请重新读取最新数据，核对后再修改。'
  } finally {
    saving.value = false
  }
}
onMounted(load)
</script>

<template>
  <section class="overflow-hidden rounded-2xl border bg-card text-card-foreground">
    <nav class="flex items-center gap-3 border-b px-4 py-3.5 text-sm sm:px-6">
      <button type="button" class="text-muted-foreground hover:underline" @click="canLeave() && emit('back')">商品管理</button>
      <span class="text-muted-foreground">/</span><strong>X 客户价</strong>
    </nav>
    <div class="space-y-4 p-4 sm:p-6">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold">{{ preview ? 'X 客户可见商品预览' : '外网商品价格' }}</h1>
          <p class="mt-1 text-xs text-muted-foreground">{{ preview ? '按当前填写的金额预览，未保存的改动仅自己可见。' : '人民币结算 · 仅对通过 X 入口注册的新账号生效' }}</p>
        </div>
        <Button v-if="preview" variant="outline" @click="preview = false">返回定价</Button>
        <Button v-else-if="editable" :disabled="loading || saving || invalid || !dirty" @click="save">{{ saving ? '保存中…' : '保存外网价' }}</Button>
      </header>
      <div v-if="error" role="alert" class="flex flex-wrap items-center gap-2 text-sm text-destructive">
        {{ error }}<Button variant="outline" size="sm" :disabled="loading || saving" @click="canLeave() && load()">重新读取</Button>
      </div>
      <p v-if="loading" role="status">正在读取在售商品…</p>
      <p v-else-if="currency !== 'CNY'" role="alert">当前站点结算币种需核对，暂不开放定价。</p>
      <template v-else-if="preview">
        <div v-if="visible.length" class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <article v-for="g in visible" :key="g.id" class="rounded-xl border p-4">
            <h2 class="mb-3 font-semibold">{{ g.title }}</h2>
            <div v-for="option in g.options" :key="option.sku_id" class="flex justify-between gap-3 py-1 text-sm">
              <span>{{ g.rows.length === 2 ? '外网价' : option.title }}</span><strong class="text-teal-700 dark:text-teal-400">{{ money(option.amount) }}</strong>
            </div>
          </article>
        </div>
        <p v-else class="text-sm">暂无可展示的商品</p>
      </template>
      <template v-else-if="groups.length">
        <div class="overflow-hidden rounded-xl border text-sm">
          <div class="x-row hidden bg-muted/60 text-xs text-muted-foreground sm:grid">
            <span>商品 / 规格</span><span>国内价 · 只读</span><span>外网价（CNY）</span><span>保存后</span>
          </div>
          <template v-for="group in editors" :key="group.id">
            <div v-for="row in group.inputs" :key="row.sku_id" class="x-row grid border-t first:border-t-0" :class="!group.single && row.sku_id && 'bg-muted/20'">
              <div class="min-w-0 break-words"><div class="font-medium">{{ !group.single && row.sku_id ? '↳ ' : '' }}{{ row.title }}</div>
                <div class="mt-1 text-xs text-muted-foreground">{{ row.hint }}</div>
              </div>
              <span class="tabular-nums"><span class="mr-2 text-muted-foreground sm:hidden">国内价</span>{{ row.retail }}</span>
              <label class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground">¥</span>
                <Input v-model="row.value" class="w-full pl-8 tabular-nums" inputmode="decimal" autocomplete="off"
                  :aria-label="row.title + ' ' + row.hint + ' 外网价'" :aria-invalid="xAmount(row.value) === null"
                  :disabled="saving || !editable" :placeholder="row.sku_id && (!group.single || group.rows[0]!.value) ? '沿用商品外网价' : '留空隐藏'" />
              </label>
              <div class="text-xs">
                <span class="mr-2 text-muted-foreground sm:hidden">保存后</span>
                <span v-if="xAmount(row.value) === null" class="text-destructive">请填写正数，最多两位小数</span>
                <span v-else-if="!group.single && !row.sku_id && group.rows.some(r => r.sku_id && r.value.trim())">以规格价为准</span>
                <strong v-else-if="effective(row, group.rows[0]!)" class="tabular-nums text-teal-700 dark:text-teal-400">{{ money(effective(row, group.rows[0]!)!) }}</strong>
                <span v-else class="text-muted-foreground">不展示</span>
              </div>
            </div>
          </template>
        </div>
        <p class="text-xs leading-5 text-muted-foreground">单规格商品只显示一行。多规格商品优先使用规格价，未填的规格沿用商品外网价。两项均空时不展示、不可购买。</p>
        <footer class="flex flex-wrap items-center justify-between gap-2">
          <span role="status" class="text-sm">X 客户可见 {{ visible.length }} / {{ groups.length }} 款</span>
          <Button variant="outline" :disabled="invalid || saving" @click="preview = true">查看 X 客户端 →</Button>
        </footer>
      </template>
      <p v-else-if="!error" class="text-sm">暂无在售规格</p>
    </div>
  </section>
</template>

<style scoped>
.x-row { align-items: center; gap: .75rem; padding: .875rem 1rem; }
@media (min-width: 640px) {
  .x-row { grid-template-columns: minmax(0, 2fr) minmax(5rem, .9fr) minmax(8rem, 1.1fr) minmax(5rem, 1.06fr); }
}
</style>
