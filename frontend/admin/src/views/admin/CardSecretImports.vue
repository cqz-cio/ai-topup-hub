<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminProduct, AdminProductSKU } from '@/api/types'
import { PackagePlus, Upload } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { getLocalizedText } from '@/utils/format'
import CardSecretBatchCreateModal from './components/CardSecretBatchCreateModal.vue'
import MappedStockImport from './components/MappedStockImport.vue'
import { mappedStockCopy } from '@/i18n/mappedStock'
import { useAdminAuthStore } from '@/stores/auth'
import { adminUrl } from '@/utils/adminBase'

const { t,locale } = useI18n()
const stockLabels=computed(()=>mappedStockCopy(locale.value))
const mode=ref<'ordinary'|'mapped'>('ordinary')
const auth=useAdminAuthStore()
const canMap=computed(()=>auth.hasPermission('POST:/admin/card-secrets/paiplus/stock-check'))

const productOptions = ref<AdminProduct[]>([])
const productOptionsLoading = ref(false)
const selectedProductValue = ref('__all__')
const productInfo = ref<AdminProduct | null>(null)
const skuFilterValue = ref('__all__')

const normalizeFilterValue = (value: string) => (value === '__all__' ? '' : value)

const parseProductId = () => {
  const normalized = normalizeFilterValue(selectedProductValue.value)
  if (!normalized) return null
  const parsed = Number(normalized)
  if (!Number.isFinite(parsed) || parsed <= 0) return null
  return Math.floor(parsed)
}

const parseSkuId = () => {
  const normalized = normalizeFilterValue(skuFilterValue.value)
  if (!normalized) return 0
  const parsed = Number(normalized)
  if (!Number.isFinite(parsed) || parsed <= 0) return 0
  return Math.floor(parsed)
}

const formatSkuSpecValues = (specValues: Record<string, string> | null | undefined) => {
  if (!specValues || typeof specValues !== 'object' || Array.isArray(specValues)) return ''
  return Object.entries(specValues as Record<string, string>)
    .map(([key, value]) => {
      const keyText = String(key || '').trim()
      const valueText = Array.isArray(value)
        ? value.map((entry) => String(entry || '').trim()).filter(Boolean).join(', ')
        : String(value ?? '').trim()
      if (!valueText) return ''
      if (!keyText) return valueText
      return `${keyText}:${valueText}`
    })
    .filter(Boolean)
    .join(' / ')
}

const buildSkuLabel = (sku: AdminProductSKU | null | undefined) => {
  const skuCode = String(sku?.sku_code || '').trim()
  const specText = formatSkuSpecValues(sku?.spec_values)
  if (skuCode && specText) return `${skuCode} · ${specText}`
  if (skuCode) return skuCode
  if (specText) return specText
  if (sku?.id) return `#${sku.id}`
  return '-'
}

const buildProductLabel = (product: AdminProduct | null | undefined) => {
  const id = Number(product?.id || 0)
  const name = getLocalizedText(product?.title || {})
  if (id > 0 && name) return `#${id} ${name}`
  if (id > 0) return `#${id}`
  return name || '-'
}

const currentProductId = computed(() => parseProductId())
const currentSkuId = computed(() => parseSkuId())

const productHint = computed(() => {
  if (!currentProductId.value) return t('admin.cardSecretImports.selectionTip')
  return t('admin.cardSecrets.productHintCurrent', { id: currentProductId.value })
})

const productInfoName = computed(() => {
  if (productInfo.value) return getLocalizedText(productInfo.value.title)
  const option = productOptions.value.find((item: AdminProduct) => Number(item?.id || 0) === currentProductId.value)
  if (!option) return ''
  return getLocalizedText(option.title || {})
})
const currentProductLabel = computed(() => {
  if (productInfo.value) return buildProductLabel(productInfo.value)
  if (currentProductId.value) return `#${currentProductId.value}`
  return '-'
})

const availableSkus = computed(() => {
  const rows = Array.isArray(productInfo.value?.skus) ? productInfo.value.skus : []
  return rows
    .filter((sku: AdminProductSKU) => Boolean(sku?.is_active))
    .map((sku: AdminProductSKU) => ({
      ...sku,
      id: Number(sku.id),
      label: buildSkuLabel(sku),
    }))
    .filter((sku: AdminProductSKU & { label: string }) => Number.isFinite(sku.id) && sku.id > 0)
})

const skuFilterDisabled = computed(() => !currentProductId.value || availableSkus.value.length === 0)
const requireExplicitSkuSelection = computed(() => !!currentProductId.value && availableSkus.value.length > 1)
const currentSkuLabel = computed(() => {
  if (!currentSkuId.value) return t('admin.cardSecrets.skuAll')
  const matched = availableSkus.value.find((sku) => sku.id === currentSkuId.value)
  if (!matched) return `#${currentSkuId.value}`
  return matched.label
})

const syncSkuSelection = () => {
  if (!currentProductId.value || availableSkus.value.length === 0) {
    skuFilterValue.value = '__all__'
    return
  }
  if (availableSkus.value.length === 1) {
    skuFilterValue.value = String(availableSkus.value[0]!.id)
    return
  }
  const matched = availableSkus.value.some((sku) => sku.id === currentSkuId.value)
  if (!matched) {
    skuFilterValue.value = '__all__'
  }
}

const productListFailed = ref(false)
const detailFailed = ref(false)
let detailRevision = 0

const loadProductOptions = async () => {
  productOptionsLoading.value = true
  productListFailed.value = false
  try {
    const options = new Map<number, AdminProduct>()
    let page = 1
    let totalPages = 1
    do {
      const response = await adminAPI.getProducts({ page, page_size: 100, is_active: 1, fulfillment_type: 'auto' })
      const list: AdminProduct[] = response.data.data || []
      for (const product of list) {
        if (product.id > 0 && product.is_active && product.fulfillment_type === 'auto') options.set(product.id, product)
      }
      totalPages = Number(response.data.pagination?.total_page || 1)
      page++
      if (!list.length) break
    } while (page <= totalPages)
    productOptions.value = [...options.values()]
  } catch {
    productListFailed.value = true
    productOptions.value = []
  } finally {
    productOptionsLoading.value = false
  }
}

const loadProductInfo = async () => {
  const productId = parseProductId()
  const revision = ++detailRevision
  detailFailed.value = false
  productInfo.value = null
  if (!productId) return
  try {
    const response = await adminAPI.getProduct(productId)
    if (revision !== detailRevision || productId !== parseProductId()) return
    const product = response.data.data
    if (!product?.is_active || product.fulfillment_type !== 'auto' || Number(product.id) !== productId) {
      selectedProductValue.value = '__all__'
      productOptions.value = productOptions.value.filter(row => row.id !== productId)
      return
    }
    productInfo.value = product
    syncSkuSelection()
  } catch {
    if (revision === detailRevision) detailFailed.value = true
  }
}

const handleProductSelectionChange = async () => {
  skuFilterValue.value = '__all__'
  await loadProductInfo()
}

const handleImportSuccess = async () => {
  await loadProductInfo()
}

const productLink = (productId: number) => adminUrl(`/products?product_id=${productId}`)

onMounted(async () => {
  await loadProductOptions()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
      <div>
        <h1 class="text-2xl font-semibold">{{ t('admin.cardSecretImports.title') }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ canMap ? stockLabels.subtitle : t('admin.cardSecretImports.subtitle') }}</p>
      </div>
      <Button class="w-full lg:w-auto" variant="outline" as-child>
        <RouterLink :to="{ path: '/card-secrets', query: { view: 'inventory' } }">
          <Upload class="mr-2 h-4 w-4" />
          {{ t('admin.cardSecretImports.inventoryAction') }}
        </RouterLink>
      </Button>
    </div>

    <div v-if="canMap">
      <div role="group" :aria-label="t('admin.cardSecretImports.title')" class="inline-flex gap-[3px] rounded-lg bg-muted p-1">
        <button v-for="tab in (['ordinary','mapped'] as const)" :key="tab" type="button" :aria-pressed="mode===tab" class="rounded-md px-2.5 py-1.5 text-sm font-medium sm:px-[15px]" :class="mode===tab ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground'" @click="mode=tab">{{ tab==='mapped' ? stockLabels.mapping : stockLabels.ordinary }}</button>
      </div>
      <MappedStockImport v-if="mode==='mapped'" />
    </div>
    <template v-if="!canMap || mode==='ordinary'">
    <div class="rounded-xl border border-border bg-card p-4 shadow-sm">
      <div class="mb-4">
        <h2 class="text-lg font-semibold text-foreground">{{ t('admin.cardSecretImports.selectionTitle') }}</h2>
        <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.cardSecretImports.selectionDescription') }}</p>
      </div>

      <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
        <div>
          <Select v-model="selectedProductValue" :disabled="productOptionsLoading || !productOptions.length" @update:modelValue="handleProductSelectionChange">
            <SelectTrigger class="h-10" :aria-label="stockLabels.chooseProduct">
              <SelectValue :placeholder="stockLabels.chooseProduct" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__all__">{{ stockLabels.chooseProduct }}</SelectItem>
              <SelectItem v-for="product in productOptions" :key="product.id" :value="String(product.id)">
                {{ buildProductLabel(product) }}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div>
          <Select v-model="skuFilterValue" :disabled="skuFilterDisabled">
            <SelectTrigger class="h-10">
              <SelectValue :placeholder="t('admin.cardSecrets.skuPlaceholder')" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="__all__">{{ t('admin.cardSecrets.skuAll') }}</SelectItem>
              <SelectItem v-for="sku in availableSkus" :key="sku.id" :value="String(sku.id)">
                {{ sku.label }}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
      </div>

      <div class="mt-4 space-y-1 text-xs text-muted-foreground">
        <p v-if="productListFailed || detailFailed" role="alert">
          {{ stockLabels.catalogError }}
          <Button size="sm" variant="link" @click="productListFailed ? loadProductOptions() : loadProductInfo()">{{ t('admin.common.retry') }}</Button>
        </p>
        <p v-else-if="productOptionsLoading">{{ t('admin.common.loading') }}</p>
        <p v-else-if="!productOptions.length">{{ stockLabels.noProducts }}</p>
        <p v-else>{{ productHint }}</p>
        <p v-if="productInfoName">
          {{ t('admin.cardSecrets.productNameLabel') }}：
          <a
            v-if="currentProductId"
            :href="productLink(currentProductId)"
            target="_blank"
            rel="noopener"
            class="text-primary underline-offset-4 hover:underline"
          >
            {{ productInfoName }}
          </a>
          <span v-else>{{ productInfoName }}</span>
        </p>
        <p v-if="currentProductId">
          {{ t('admin.cardSecrets.skuLabel') }}：{{ currentSkuLabel }}
        </p>
      </div>
    </div>

    <div v-if="!currentProductId" class="rounded-xl border-2 border-dashed border-primary/30 bg-primary/5 p-8">
      <div class="mx-auto max-w-xl space-y-4 text-center">
        <div class="mx-auto flex h-16 w-16 items-center justify-center rounded-full bg-primary/10">
          <PackagePlus class="h-8 w-8 text-primary" />
        </div>
        <h2 class="text-xl font-semibold text-foreground">{{ t('admin.cardSecretImports.emptyTitle') }}</h2>
        <p class="text-sm text-muted-foreground">{{ t('admin.cardSecretImports.emptyDescription') }}</p>
      </div>
    </div>

    <div v-else-if="productInfo" class="space-y-4">
      <div class="rounded-xl border border-primary/20 bg-primary/5 p-4">
        <div class="flex flex-col gap-2 lg:flex-row lg:items-center lg:justify-between">
          <div>
            <p class="text-sm font-medium text-foreground">{{ t('admin.cardSecretImports.targetTitle') }}</p>
            <p class="mt-1 text-sm text-muted-foreground">{{ currentProductLabel }}</p>
            <p class="mt-1 text-xs text-muted-foreground">
              {{ t('admin.cardSecrets.skuLabel') }}：{{ currentSkuLabel }}
            </p>
          </div>
          <Button size="sm" variant="outline" as-child>
            <RouterLink :to="{ path: '/card-secrets', query: { view: 'inventory' } }">
              {{ t('admin.cardSecretImports.inventoryAction') }}
            </RouterLink>
          </Button>
        </div>
        <p class="mt-3 text-xs text-muted-foreground">{{ t('admin.cardSecretImports.targetHint') }}</p>
        <p v-if="requireExplicitSkuSelection && !currentSkuId" class="mt-2 text-xs text-destructive">
          {{ t('admin.cardSecrets.errors.skuRequired') }}
        </p>
      </div>

      <div>
        <div class="mb-4">
          <h2 class="text-lg font-semibold text-foreground">{{ t('admin.cardSecretImports.readyTitle') }}</h2>
          <p class="mt-1 text-sm text-muted-foreground">{{ t('admin.cardSecretImports.readyDescription') }}</p>
        </div>
        <CardSecretBatchCreateModal
          :model-value="true"
          :product-id="currentProductId || 0"
          :sku-id="currentSkuId"
          :require-sku-selection="requireExplicitSkuSelection"
          @success="handleImportSuccess"
        />
      </div>
    </div>
    </template>
  </div>
</template>
