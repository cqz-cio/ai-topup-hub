<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RotateCcw } from 'lucide-vue-next'
import { adminAPI } from '@/api/admin'
import type { AdminProduct } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { formatMoney, getLocalizedText } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'
import {
  buildUserPricePayload, defaultAlipayRate, normalizeAlipayRate,
  type UserPriceDraft, type UserPriceInput, type UserPricingUpdate,
} from '@/utils/userPricing'

const props = defineProps<{ userId: number; siteCurrency: string }>()
const { t } = useI18n()
const products = ref<AdminProduct[]>([])
const saved = ref<UserPriceInput[]>([])
const drafts = ref<UserPriceDraft[]>([])
const savedRate = ref<string | null>(null)
const rateDraft = ref('')
const rate = computed(() => normalizeAlipayRate(rateDraft.value))
const rateLabel = computed(() => {
  if (rate.value === null || rate.value === defaultAlipayRate) return t('admin.userPrices.defaultRate')
  return t(rate.value === '0.00' ? 'admin.userPrices.free' : 'admin.userPrices.custom')
})
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const search = ref('')
let loadVersion = 0

const rowsForProduct = (productId: number) => drafts.value.filter((row) => row.product_id === productId)
const scopeLabel = (product: AdminProduct, skuId: number) => {
  if (!skuId) return t('admin.userPrices.allSkus')
  const sku = product.skus?.find((row) => row.id === skuId)
  return Object.values(sku?.spec_values || {}).join(' / ') || sku?.sku_code || `#${skuId}`
}
const retailPrice = (product: AdminProduct, skuId: number) => {
  const amount = skuId ? product.skus?.find((row) => row.id === skuId)?.price_amount : product.price_amount
  return formatMoney(amount ?? product.price_amount, props.siteCurrency)
}
const visibleProducts = computed(() => {
  const text = search.value.trim().toLowerCase()
  if (!text) return products.value
  return products.value.filter((product) => `${Object.values(product.title).join(' ')} ${product.slug} ${product.id}`.toLowerCase().includes(text))
})
const pricesChanged = computed(() => drafts.value.some((row) => {
  const original = saved.value.find((price) => price.product_id === row.product_id && price.sku_id === row.sku_id)
  return row.price.trim() !== (original ? String(original.price_amount) : '')
}))
const canSave = computed(() => !loading.value && !saving.value && savedRate.value !== null &&
  rate.value !== null && (rate.value !== savedRate.value || pricesChanged.value))

const load = async () => {
  const version = ++loadVersion
  const userId = props.userId
  loading.value = true
  error.value = ''
  products.value = []
  drafts.value = []
  saved.value = []
  savedRate.value = null
  rateDraft.value = ''
  try {
    const [priceResponse, firstPage] = await Promise.all([
      adminAPI.getUserPrices(userId),
      adminAPI.getProducts({ page: 1, page_size: 100, is_active: true }),
    ])
    const allProducts: AdminProduct[] = firstPage.data.data || []
    const totalPages = firstPage.data.pagination?.total_page || 1
    for (let page = 2; page <= totalPages; page++) {
      const response = await adminAPI.getProducts({ page, page_size: 100, is_active: true })
      allProducts.push(...(response.data.data || []))
    }
    if (version !== loadVersion || userId !== props.userId) return
    const pricing = priceResponse.data.data
    const currentRate = normalizeAlipayRate(pricing?.alipay_fee_rate)
    if (!Array.isArray(pricing?.prices) || currentRate === null) throw new Error(t('admin.userPrices.loadFailed'))
    saved.value = pricing.prices
    products.value = allProducts
    drafts.value = allProducts.flatMap((product) => {
      const skus = (product.skus || []).filter((sku) => sku.is_active)
      const scopes = [0, ...skus.filter((sku) => skus.length > 1 || saved.value.some((price) => price.product_id === product.id && price.sku_id === sku.id)).map((sku) => sku.id)]
      return scopes.map((skuId) => {
        const price = saved.value.find((row) => row.product_id === product.id && row.sku_id === skuId)
        return { product_id: product.id, sku_id: skuId, price: price ? String(price.price_amount) : '' }
      })
    })
    savedRate.value = currentRate
    rateDraft.value = String(Number(currentRate))
  } catch (err: any) {
    if (version === loadVersion) error.value = err?.message || t('admin.userPrices.loadFailed')
  } finally {
    if (version === loadVersion) loading.value = false
  }
}

const save = async () => {
  if (!canSave.value || rate.value === null) return
  const payload: UserPricingUpdate = {}
  if (rate.value !== savedRate.value) payload.alipay_fee_rate = rate.value
  error.value = ''
  try { if (pricesChanged.value) payload.prices = buildUserPricePayload(saved.value, drafts.value).prices }
  catch { error.value = t('admin.userPrices.invalid'); return }
  const version = loadVersion
  saving.value = true
  try {
    await adminAPI.setUserPrices(props.userId, payload)
    if (version !== loadVersion) return
    if (payload.alipay_fee_rate !== undefined) {
      savedRate.value = payload.alipay_fee_rate
      rateDraft.value = String(Number(payload.alipay_fee_rate))
    }
    if (payload.prices) {
      saved.value = payload.prices
      for (const row of drafts.value) {
        row.price = payload.prices.find((price) => price.product_id === row.product_id && price.sku_id === row.sku_id)?.price_amount || ''
      }
    }
    notifySuccess(t('admin.userPrices.saved'))
  } catch (err: any) {
    if (version === loadVersion) error.value = err?.message || t('admin.userPrices.saveFailed')
  } finally { saving.value = false }
}

watch(() => props.userId, load, { immediate: true })
</script>

<template>
  <form class="space-y-4 rounded-xl border border-border bg-card p-4 sm:p-6" @submit.prevent="save">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div class="min-w-0">
        <h2 class="text-lg font-semibold">{{ t('admin.userPrices.heading') }}</h2>
        <p class="mt-1 text-sm leading-6 text-muted-foreground">{{ t('admin.userPrices.hint') }}</p>
        <p class="mt-1 text-xs leading-5 text-muted-foreground">{{ t('admin.userPrices.scopeHint') }}</p>
      </div>
      <div class="flex shrink-0 gap-2">
        <Button type="button" variant="outline" :disabled="loading || saving" @click="load">{{ t('admin.userPrices.reload') }}</Button>
        <Button type="submit" :disabled="!canSave">{{ saving ? t('admin.userPrices.saving') : t('admin.userPrices.save') }}</Button>
      </div>
    </div>
    <div v-if="error" role="alert" class="rounded-lg border border-destructive/30 p-3 text-sm text-destructive">{{ error }}</div>
    <section v-if="savedRate !== null" class="fee rounded-lg border border-border">
      <div>
        <div class="flex items-center gap-2">
          <label for="alipay-rate" class="text-sm font-semibold">{{ t('admin.userPrices.alipayRate') }}</label>
          <span class="rate-kind">{{ rateLabel }}</span>
        </div>
        <p id="alipay-help" class="mt-1 text-xs leading-5 md:mt-[5px]" :class="rate === null ? 'text-destructive' : 'text-muted-foreground'">
          {{ t(rate === null ? 'admin.userPrices.invalidRate' : 'admin.userPrices.rateHelp') }}
        </p>
      </div>
      <div class="fee-settings">
        <div class="fee-edit">
          <div class="rate-box">
            <Input id="alipay-rate" v-model="rateDraft" class="bg-background pr-8 font-medium tabular-nums" type="text"
              inputmode="decimal" autocomplete="off" :disabled="saving" :aria-invalid="rate === null" aria-describedby="alipay-help" />
            <span aria-hidden="true">%</span>
          </div>
          <button type="button" class="reset-rate" :disabled="saving || rate === defaultAlipayRate" @click="rateDraft = String(Number(defaultAlipayRate))">
            <RotateCcw :size="14" />{{ t('admin.userPrices.resetRate') }}
          </button>
        </div>
        <div class="fee-example text-muted-foreground" aria-live="polite">
          {{ t('admin.userPrices.rateExample') }} <strong class="font-semibold text-foreground tabular-nums">{{ rate === null ? '—' : t('admin.userPrices.rateAmount', { amount: rate }) }}</strong>
        </div>
      </div>
    </section>
    <Input v-model="search" class="sm:max-w-md" :placeholder="t('admin.userPrices.search')" :aria-label="t('admin.userPrices.search')" />
    <p v-if="loading" class="py-8 text-center text-muted-foreground">{{ t('admin.common.loading') }}</p>
    <div v-else class="overflow-x-auto rounded-lg border border-border">
      <Table class="min-w-0 sm:min-w-[560px]">
        <TableHeader class="hidden sm:table-header-group">
          <TableRow>
            <TableHead>{{ t('admin.userPrices.product') }}</TableHead>
            <TableHead class="w-32">{{ t('admin.userPrices.retail') }}</TableHead>
            <TableHead class="w-56">{{ t('admin.userPrices.personal', { currency: siteCurrency }) }}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody class="block sm:table-row-group">
          <TableRow v-if="!visibleProducts.length"><TableCell colspan="3" class="py-8 text-center text-muted-foreground">{{ t('admin.userPrices.empty') }}</TableCell></TableRow>
          <template v-for="product in visibleProducts" :key="product.id">
            <TableRow v-for="row in rowsForProduct(product.id)" :key="`${row.product_id}:${row.sku_id}`" class="grid gap-2 p-3 sm:table-row sm:p-0">
              <TableCell class="block max-w-md p-0 sm:table-cell sm:p-2">
                <div class="whitespace-normal break-words font-medium">{{ getLocalizedText(product.title) }}</div>
                <div class="mt-1 text-xs text-muted-foreground">#{{ product.id }} · {{ scopeLabel(product, row.sku_id) }}</div>
              </TableCell>
              <TableCell class="flex items-center justify-between gap-2 p-0 sm:table-cell sm:p-2"><span class="text-xs text-muted-foreground sm:hidden">{{ t('admin.userPrices.retail') }}</span><span class="font-mono">{{ retailPrice(product, row.sku_id) }}</span></TableCell>
              <TableCell class="block p-0 sm:table-cell sm:p-2">
                <span class="mb-1 block text-xs text-muted-foreground sm:hidden">{{ t('admin.userPrices.personal', { currency: siteCurrency }) }}</span>
                <div class="flex items-center gap-1">
                  <Input v-model="row.price" type="text" inputmode="decimal" autocomplete="off" :disabled="saving" :placeholder="row.sku_id ? t('admin.userPrices.inheritProduct') : t('admin.userPrices.inherit')" :aria-label="`${getLocalizedText(product.title)} ${scopeLabel(product, row.sku_id)} ${t('admin.userPrices.priceLabel')}`" />
                  <Button v-if="row.price" type="button" variant="ghost" size="sm" :disabled="saving" @click="row.price = ''">{{ t('admin.userPrices.clear') }}</Button>
                </div>
              </TableCell>
            </TableRow>
          </template>
        </TableBody>
      </Table>
    </div>
  </form>
</template>

<style scoped>
.fee {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 16px 18px;
  background: hsl(var(--muted) / .44);
}
.rate-kind {
  padding: 1px 7px;
  border: 1px solid hsl(var(--border));
  border-radius: 5px;
  color: hsl(var(--muted-foreground));
  background: hsl(var(--background));
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  white-space: nowrap;
}
.fee-edit, .fee-settings { display: flex; align-items: center; gap: 16px; }
.fee-settings { gap: 24px; }
.rate-box { position: relative; width: 118px; min-width: 0; }
.rate-box input[aria-invalid=true] { outline: 1px solid hsl(var(--destructive)); }
.rate-box span {
  position: absolute;
  right: 12px;
  top: 50%;
  transform: translateY(-50%);
  font-size: 14px;
  pointer-events: none;
  color: hsl(var(--muted-foreground));
}
.reset-rate {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 34px;
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
}
.reset-rate:disabled { color: hsl(var(--muted-foreground)); }
.reset-rate:enabled:hover { color: #1668ca; cursor: pointer; }
.fee-example {
  border-left: 1px solid hsl(var(--border));
  padding-left: 24px;
  font-size: 13px;
  line-height: 22px;
  white-space: nowrap;
}
@media (max-width: 940px) {
  .fee-settings { flex-direction: column; align-items: flex-start; gap: 4px; }
  .fee-example { padding: 0; border: 0; font-size: 12px; }
}
@media (max-width: 767px) {
  .fee { flex-direction: column; align-items: stretch; gap: 12px; padding: 14px; }
  .fee-edit { gap: 14px; width: 100%; }
  .fee-settings { gap: 6px; }
  .rate-box { flex: 1; width: auto; }
  .fee-example { white-space: normal; }
}
@media (max-width: 355px) {
  .fee { padding: 12px; }
  .fee-edit { gap: 10px; }
}
</style>
