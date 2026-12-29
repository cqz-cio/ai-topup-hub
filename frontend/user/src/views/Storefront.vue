<template>
  <div class="storefront" :class="{ 'storefront-products': catalogOnly }">
    <a class="skip-link" href="#catalog-content">{{ t('shopUi.skipCatalog') }}</a>
    <section v-if="!catalogOnly" class="store-hero" aria-labelledby="store-title">
      <div class="hero-copy">
        <p class="commerce-eyebrow"><span class="hero-dot" aria-hidden="true"></span>{{ t('shopUi.heroEyebrow') }}</p>
        <h1 id="store-title">{{ heroText('heroTitle') }}<br /><span>{{ heroText('heroAccent') }}</span></h1>
        <p class="hero-description">{{ heroText('heroDescription') }}</p>
        <div class="hero-actions">
          <a href="#catalog-content" class="store-button is-primary">{{ t('shopUi.browse') }}<ArrowRight :size="17" aria-hidden="true" /></a>
          <RouterLink :to="authStore.isAuthenticated ? '/me/orders' : '/guest/orders'" class="store-text-link">{{ t('shopUi.lookupAction') }}<ArrowUpRight :size="16" aria-hidden="true" /></RouterLink>
        </div>
      </div>
      <div class="hero-guide">
        <div class="hero-guide-heading"><ShoppingBag :size="19" aria-hidden="true" /><span>{{ siteName }}</span><span class="guide-caption">{{ t('shopUi.brandLine') }}</span></div>
        <h2>{{ t('shopUi.flowTitle') }}</h2>
        <ol class="hero-flow">
          <li v-for="(key, index) in flowKeys" :key="key">
            <span class="hero-flow-number">0{{ index + 1 }}</span>
            <div><strong>{{ t(`shopUi.steps.${key}`) }}</strong><p>{{ t(`shopUi.stepHints.${key}`) }}</p></div>
            <ArrowUpRight v-if="index === 3" :size="18" aria-hidden="true" />
          </li>
        </ol>
      </div>
    </section>

    <main id="catalog-content" class="catalog-section" tabindex="-1">
      <div class="catalog-toolbar">
        <div><p class="commerce-eyebrow">{{ t('shopUi.catalog') }}</p><component :is="catalogOnly ? 'h1' : 'h2'" class="catalog-title">{{ guideTitle || (search.trim() ? t('shopUi.searchResults') : (categoryHeading || (catalogOnly ? t('shopUi.productsTitle') : t('shopUi.allProducts')))) }}<span v-if="!initialLoading && !loadFailed" role="status">{{ t('shopUi.productCount', { count: visibleProducts.length }) }}</span></component></div>
        <RouterLink v-if="isPro100Page && gptRecharge.path" :to="gptRecharge.path" class="store-text-link">查看全部 GPT 充值方案<ArrowRight :size="14" aria-hidden="true" /></RouterLink>
        <label v-else-if="!isPro100Page" class="catalog-search">
          <Search :size="18" aria-hidden="true" /><span class="sr-only">{{ t('shopUi.search') }}</span>
          <input v-model="search" type="search" :placeholder="t('shopUi.search')" />
        </label>
      </div>
      <div class="catalog-shell">
        <aside class="catalog-sidebar" :aria-label="t('shopUi.categories')">
          <h3>{{ t('shopUi.categories') }}</h3>
          <nav class="category-nav desktop-category-nav" :aria-label="t('shopUi.categories')">
            <button type="button" :aria-pressed="selectedCategory === ''" :class="{ active: selectedCategory === '' }" @click="selectCategory('')">{{ t('shopUi.allProducts') }}<span>{{ products.length }}</span></button>
            <button v-for="category in categories" :key="category" type="button" :aria-pressed="selectedCategory === category" :class="{ active: selectedCategory === category }" @click="selectCategory(category)">{{ category }}<ArrowUpRight :size="13" aria-hidden="true" /></button>
          </nav>
          <nav class="mobile-category-nav" :aria-label="t('shopUi.categories')">
            <button type="button" :aria-pressed="!selectedCategory" :class="{ active: !selectedCategory }" @click="selectCategory('')">{{ t('shopUi.allProducts') }}</button>
            <button v-for="category in categories.slice(0, 2)" :key="category" type="button" :aria-pressed="selectedCategory === category" :class="{ active: selectedCategory === category }" @click="selectCategory(category)" :aria-label="category" :title="category">{{ category.startsWith('GPT（') ? 'GPT' : category }}</button>
            <details v-if="categories.length > 2" ref="moreCategories" class="more-categories" @keydown.esc="closeMoreCategories">
              <summary :class="{ active: categories.slice(2).includes(selectedCategory) }">{{ categories.slice(2).includes(selectedCategory) ? selectedCategory : t('shopUi.moreCategories') }}<ChevronDown :size="14" /></summary>
              <div class="more-category-options">
                <button v-for="category in categories.slice(2)" :key="category" type="button" :aria-pressed="selectedCategory === category" @click="selectCategory(category); closeMoreCategories()">{{ category }}<Check v-if="selectedCategory === category" :size="14" /></button>
              </div>
            </details>
          </nav>
          <div class="purchase-help">
            <ClipboardList :size="21" aria-hidden="true" /><h3>{{ t('shopUi.helpTitle') }}</h3><p>{{ t('shopUi.helpDescription') }}</p>
            <template v-if="supportWechat"><span>{{ t('shopUi.wechat') }}</span><button type="button" class="wechat-copy" @click="copyWechat">{{ supportWechat }}<Copy :size="13" aria-hidden="true" /></button><span v-if="copyMessage" role="status">{{ copyMessage }}</span></template>
            <SupportContacts />
          </div>
        </aside>
        <div class="catalog-main">
          <RouterLink v-if="!catalogOnly && !appStore.isResellerTenant && gptRecharge.path" :to="gptRecharge.path" class="mobile-recharge-link store-text-link">GPT 充值方案与购买须知<ArrowUpRight :size="14" aria-hidden="true" /></RouterLink>
          <p v-if="isRechargePage" class="recharge-intro">{{ gptRecharge.summary }} <a class="store-text-link" href="#gpt-recharge-guide">查看购买须知<ArrowRight :size="14" aria-hidden="true" /></a></p>
          <p v-if="isPro100Page" class="recharge-intro">{{ pro100.summary }} <a class="store-text-link" href="#pro100-guide">怎么选地区<ArrowRight :size="14" aria-hidden="true" /></a></p>
          <div v-else class="delivery-notice"><Info :size="15" aria-hidden="true" /><p><span class="full-delivery-hint">{{ t('shopUi.deliveryNotice') }}</span><span class="compact-delivery-hint">{{ t('shopUi.chooseProductHint') }}</span></p></div>
          <div v-if="initialLoading" class="product-grid" :aria-label="t('shopUi.loading')" aria-busy="true">
            <div v-for="index in 6" :key="index" class="product-skeleton"><div></div><p></p><p></p><p></p></div>
          </div>
          <div v-else-if="loadFailed" class="catalog-empty" role="alert">
            <PackageOpen :size="36" aria-hidden="true" /><h3>{{ t('shopUi.loadFailed') }}</h3><p>{{ t('shopUi.loadFailedHint') }}</p>
            <button type="button" class="store-button is-primary" :disabled="refreshing" @click="refreshProducts">{{ refreshing ? t('shopUi.reloading') : t('shopUi.reload') }}</button>
          </div>
          <div v-else-if="isPro100Page && !visibleProducts.length" class="catalog-empty" role="status">
            <PackageOpen :size="36" aria-hidden="true" /><h3>{{ pro100.empty }}</h3>
            <button type="button" class="store-button" :disabled="refreshing" @click="refreshProducts">{{ refreshing ? t('shopUi.reloading') : t('shopUi.reload') }}</button>
          </div>
          <div v-else-if="visibleProducts.length === 0" class="catalog-empty">
            <PackageOpen :size="36" aria-hidden="true" /><h3>{{ t(products.length ? 'shopUi.noMatch' : 'shopUi.noProducts') }}</h3><p>{{ t(products.length ? 'shopUi.noMatchHint' : 'shopUi.noProductsHint') }}</p>
            <button v-if="products.length" type="button" class="store-button" @click="clearFilters">{{ t('shopUi.allProducts') }}</button>
          </div>
          <template v-else>
          <section v-for="group in visibleProductGroups" :key="group.category" class="catalog-group" :aria-label="group.category">
          <header v-if="!isPro100Page" class="catalog-group-heading">
            <h3>{{ group.category }}<span>{{ t('shopUi.productCount', { count: group.products.length }) }}</span></h3>
            <RouterLink v-if="!guideTitle && !appStore.isResellerTenant && group.products.some(product => gptRecharge.productCategories.includes(product.category?.slug || ''))" :to="gptRecharge.path" class="store-text-link">GPT 充值方案与购买须知<ArrowUpRight :size="14" aria-hidden="true" /></RouterLink>
            <OceanPriceSort
              :model-value="categoryPriceOrders[group.category] || 'asc'"
              :category="group.category"
              @update:model-value="categoryPriceOrders[group.category] = $event"
            />
          </header>
          <CodexCreditsSection v-if="group.hasCredits" :products="group.products" catalog>
            <template #products>
              <div class="product-grid">
                <StorefrontProductCard v-for="product in group.products" :key="product.slug" v-bind="cardProps(product)" :credits="codexCreditPoints(product) !== undefined" @image-error="failedImages.add(product.slug)" />
              </div>
            </template>
          </CodexCreditsSection>
          <div v-else class="product-grid">
            <StorefrontProductCard v-for="product in group.products" :key="product.slug" v-bind="cardProps(product)" @image-error="failedImages.add(product.slug)" />
          </div>
          </section>
          </template>
          <p v-if="!isPro100Page" class="catalog-note">{{ t('shopUi.catalogHint') }}</p>
          <section v-if="isPro100Page" id="pro100-guide" class="recharge-guide" aria-label="Pro 100 选购说明">
            <ProductDetailContent :html="pro100Guide" reading-surface />
          </section>
          <section v-if="isRechargePage && !initialLoading && !loadFailed" id="gpt-recharge-guide" class="recharge-guide" aria-label="GPT 充值购买须知">
            <ProductDetailContent :html="gptRechargeHtml" reading-surface />
          </section>
        </div>
      </div>
    </main>
    <section v-if="!catalogOnly" class="order-lookup" aria-labelledby="lookup-title">
      <div class="lookup-copy"><p class="commerce-eyebrow">{{ t('shopUi.deliveryEyebrow') }}</p><h2 id="lookup-title">{{ t('shopUi.lookupTitle') }}</h2><p>{{ t('shopUi.lookupHint') }}</p></div>
      <div class="lookup-actions"><RouterLink to="/me/orders" class="store-button is-primary">{{ t('shopUi.memberOrders') }}<ArrowUpRight :size="16" aria-hidden="true" /></RouterLink><RouterLink to="/guest/orders" class="store-button">{{ t('shopUi.guestOrders') }}</RouterLink></div>
    </section>
    <p v-if="!catalogOnly" class="store-service-note"><Check :size="14" aria-hidden="true" />{{ t('shopUi.flowDescription') }}</p>
  </div>
</template>

<script setup lang="ts">
import '../styles/storefrontGlass.css'
import SupportContacts from '../components/SupportContacts.vue'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { ArrowUpRight, ArrowRight, ChevronDown, Check, Copy, Info, PackageOpen, Search, ShoppingBag, ClipboardList } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { categoryAPI, productAPI } from '../api/product'
import { pageDescription, catalogDescription, needsDescription } from '../utils/publicDescriptions'
import { useAppStore } from '../stores/app'
import { useUserAuthStore } from '../stores/userAuth'
import { usePageSeo } from '../composables/usePageSeo'
import { useHead } from '@unhead/vue'
import { schemaJSON } from '../utils/siteIdentity'
import { categoryPageTitle } from '../utils/pageTitles'
import type { PublicCategory } from '../utils/category'
import { seoText } from '../utils/seo'
import { rechargeCardIntro, resolveRechargeGuide, rechargeHtml, rewriteCatalogLinks } from '../utils/gptRecharge'
import { pro100, pro100Products, pro100Price } from '../utils/pro100'
import ProductDetailContent from '../components/product/ProductDetailContent.vue'
import CodexCreditsSection from '../components/commerce/CodexCreditsSection.vue'
import { offerDeadline, saleMoney, saleSaving } from '../utils/timedOffer'
import { useOfferExpiry } from '../composables/useOfferExpiry'
import StorefrontProductCard from '../components/commerce/StorefrontProductCard.vue'
import OceanPriceSort from '../components/commerce/OceanPriceSort.vue'
import { codexCreditPoints } from '../utils/codexCredits'
import { matchesProductSearch } from '../utils/productSearch'
import { getImageUrl } from '../utils/image'
import { getCatalogGlassCover } from '../utils/catalogGlass'
import { warmCatalogImages } from '../utils/mediaLoading'
import { storefrontDisplayDetails } from '../data/storefrontCatalog'
import {
  canPurchaseStorefrontProduct,
  loadStorefrontProducts,
  populatedStorefrontCategories,
  storefrontPrice,
  sortStorefrontProducts,
  storefrontStockQuantity,
  storefrontText,
  type StorefrontProduct,
  type StorefrontPriceOrder,
} from '../utils/storefront'

// Both entry points render this catalog so card and responsive changes stay in sync.
const { catalogOnly = false } = defineProps<{ catalogOnly?: boolean }>()
const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const heroText = (key: 'heroTitle' | 'heroAccent' | 'heroDescription') =>
  t((appStore.isResellerTenant ? 'shopUi.resellerHero.' : 'shopUi.') + key)
const gptRecharge = computed(() => resolveRechargeGuide(appStore.config?.catalog_links || {}))
const gptRechargeHtml = computed(() => rechargeHtml(gptRecharge.value))
const isRechargePage = computed(() => catalogOnly && route.params.slug === gptRecharge.value.categorySlug && !appStore.isResellerTenant)
const isPro100Page = computed(() => catalogOnly && route.name === 'pro100-selection' && !appStore.isResellerTenant)
const guideTitle = computed(() => isPro100Page.value ? pro100.title : isRechargePage.value ? gptRecharge.value.title : '')
const pro100Guide = computed(() => rewriteCatalogLinks(pro100.guide, appStore.config?.catalog_links || {}))
const authStore = useUserAuthStore()
const { t } = useI18n()
const flowKeys = ['cart', 'checkout', 'payment', 'delivery'] as const
const siteName = computed(
  () => String(appStore.config?.brand?.site_name || '').trim() || 'π星卡社',
)
const supportWechat = computed(
  () =>
    String(appStore.config?.contact?.wechat || '').trim() ||
    (appStore.isResellerTenant ? '' : 'Cqz0924ttxk'),
)
const products = ref<StorefrontProduct[]>([])
const categoryRows = ref<PublicCategory[]>([])
const categoryDirectoryLoaded = ref(false)
const initialLoading = ref(true)
const refreshing = ref(false)
const loadFailed = ref(false)
const selectedCategory = ref('')
const currentCategory = computed(() => categoryRows.value.find(row => row.slug === route.params.slug || row.slug_aliases?.includes(String(route.params.slug))))
const categoryHeading = computed(() => categoryPageTitle(selectedCategory.value, appStore.locale))
const moreCategories = ref<HTMLDetailsElement | null>(null)
const closeMoreCategories = () => {
  const menu = moreCategories.value
  if (!menu) return
  const restoreFocus = menu.contains(document.activeElement)
  menu.open = false
  if (restoreFocus) menu.querySelector('summary')?.focus()
}
const categoryPriceOrders = ref<Record<string, StorefrontPriceOrder>>({})
const search = ref('')
const failedImages = ref(new Set<string>())
const copyMessage = ref('')
const displayDetails = (product: StorefrontProduct) =>
  appStore.isResellerTenant ? undefined : storefrontDisplayDetails[product.slug]
const productTitle = (product: StorefrontProduct) =>
  storefrontText(product.title, appStore.locale) || t('shopUi.product')
const productCategory = (product: StorefrontProduct) =>
  storefrontText(product.category?.name, appStore.locale) ||
  displayDetails(product)?.category ||
  t('shopUi.otherProducts')
const categories = computed(() => populatedStorefrontCategories(
  categoryRows.value.map((category) => storefrontText(category?.name, appStore.locale)),
  products.value.map(productCategory),
))
const syncCategoryFromRoute = () => {
  // Only a complete successful refresh can establish that a category is empty.
  if (initialLoading.value || loadFailed.value) return
  if (!catalogOnly) {
    if (!categories.value.includes(selectedCategory.value)) selectedCategory.value = ''
    return
  }
  if (isPro100Page.value) {
    const row = products.value.find(product => product.category?.slug === gptRecharge.value.categorySlug)
    selectedCategory.value = row ? productCategory(row) : ''
    return
  }
  const category = route.name === 'category-products'
    ? categoryRows.value.find((row) => row.slug === route.params.slug || row.slug_aliases?.includes(String(route.params.slug)))
    : undefined
  if (category?.slug && category.slug !== route.params.slug) {
    void router.replace({ name: 'category-products', params: { ...route.params, slug: category.slug }, query: route.query, hash: route.hash })
  }
  const name = category
    ? storefrontText(category.name, appStore.locale)
    : ''
  selectedCategory.value = categories.value.includes(name) ? name : ''
  if (route.name === 'category-products' && categoryDirectoryLoaded.value && !selectedCategory.value) {
    void router.replace({ name: 'products', query: route.query, hash: route.hash })
  }
}
const selectCategory = (category: string) => {
  closeMoreCategories()
  selectedCategory.value = category
  if (!catalogOnly) return
  const row = categoryRows.value.find((item) => storefrontText(item.name, appStore.locale) === category)
  if (category && row?.slug) {
    void router.replace({ name: 'category-products', params: { slug: row.slug } })
  } else if (!category && (route.name === 'category-products' || isPro100Page.value)) {
    void router.replace({ name: 'products' })
  }
}
watch(() => [route.name, route.params.slug, appStore.locale], syncCategoryFromRoute)
const visibleProducts = computed(() =>
  isPro100Page.value ? pro100Products(products.value, gptRecharge.value.categorySlug) : products.value.filter((product) => {
    if (
      selectedCategory.value &&
      productCategory(product) !== selectedCategory.value
    )
      return false
    return matchesProductSearch(product, search.value, [productCategory(product), displayDetails(product)?.deliveryType || ''])
  }),
)
// Share the directory order instead of promoting credits ahead of every category.
const visibleProductGroups = computed(() =>
  isPro100Page.value
    ? [{ category: '可购的 Pro 100 商品', products: visibleProducts.value, hasCredits: false }]
    : categories.value
    .map((category) => ({
      category,
      products: sortStorefrontProducts(
        visibleProducts.value.filter((product) => productCategory(product) === category),
        categoryPriceOrders.value[category] || 'asc',
      ),
    }))
    .filter((group) => group.products.length)
    .map((group) => ({ ...group, hasCredits: group.products.some((product) => codexCreditPoints(product) !== undefined) })),
)
const orderedProducts = computed(() =>
  visibleProductGroups.value.flatMap(group => group.products),
)
const priorityProducts = computed(() => new Set(orderedProducts.value.slice(0, 3).map(product => product.slug)))
const canPurchase = (product: StorefrontProduct) =>
  !loadFailed.value && canPurchaseStorefrontProduct(product)
const stockLabel = (product: StorefrontProduct) => {
  if (!canPurchase(product)) return t('shopUi.outOfStock')
  const quantity = storefrontStockQuantity(product)
  if (quantity !== null) return t('productDetail.skuStockRemaining', { count: quantity })
  return t(product.stock_status === 'unlimited'
    ? 'productDetail.skuStockUnlimited'
    : 'productDetail.skuStockInStock')
}
const productImage = (product: StorefrontProduct) => {
  const images = Array.isArray(product.images)
    ? product.images
    : product.images?.images
  // The imported Gmail catalog accidentally referenced a Gemini thumbnail.
  if (
    product.slug === 'zxa-23' &&
    images?.[0]?.endsWith('/294d28a8dc515316e378f8e150fa6d.jpg') &&
    displayDetails(product)
  )
    return displayDetails(product)?.image || ''
  return images?.[0]
    ? getImageUrl(images[0])
    : displayDetails(product)?.image || ''
}
watch(() => orderedProducts.value.map(product => {
  const image = productImage(product)
  return (!appStore.isResellerTenant && getCatalogGlassCover(image)) || image
}).join('\n'), (images, _previous, onCleanup) => {
  onCleanup(warmCatalogImages(images.split('\n')))
}, { flush: 'post' })
const formattedPrice = (product: StorefrontProduct) => {
  const amount = isPro100Page.value ? pro100Price(product) : storefrontPrice(product)
  if (amount === null) return '—'
  const currency = String(appStore.config?.currency || 'CNY').toUpperCase()
  try {
    return new Intl.NumberFormat(appStore.locale, {
      style: 'currency',
      currency,
      useGrouping: false,
      minimumFractionDigits: (product.skus?.length ?? 0) > 1 && !Number.isInteger(amount) ? 2 : 0,
      maximumFractionDigits: 2,
    }).format(amount)
  } catch {
    return `${amount} ${currency}`
  }
}
// Both ordinary and points products use the same presentation and live pricing.
const cardProps = (product: StorefrontProduct) => ({
  slug: product.slug,
  title: productTitle(product),
  category: productCategory(product),
  image: failedImages.value.has(product.slug) ? '' : productImage(product),
  priority: priorityProducts.value.has(product.slug),
  details: displayDetails(product),
  selectionIntro: rechargeCardIntro(product, appStore.locale, appStore.isResellerTenant),
  fulfillmentType: product.fulfillment_type,
  purchaseType: product.purchase_type,
  price: product.price_unavailable ? t('timedOffer.unavailable') : formattedPrice(product),
  arrival: product.new_arrival,
  offer: product.timed_offer,
  regular: saleMoney(product.timed_offer?.regular, appStore.config?.currency),
  saving: saleSaving(product.timed_offer?.regular, product.effective_price_amount, appStore.config?.currency),
  stock: stockLabel(product),
  purchasable: !product.price_unavailable && canPurchase(product),
  multipleSkus: (product.skus?.length || 0) > 1,
})
const clearFilters = () => {
  selectCategory('')
  search.value = ''
}
let disposed = false
let refreshTimer: ReturnType<typeof setInterval> | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
let productRequest = 0

const refreshProducts = async () => {
  if (disposed) return
  const request = ++productRequest
  const token = authStore.token
  refreshing.value = true
  try {
    const [next, categoryResponse] = await Promise.all([
      loadStorefrontProducts(
        async (page) => (await productAPI.list({ page, page_size: 100 })).data,
      ),
      categoryAPI.list().catch(() => undefined),
    ])
    if (disposed || request !== productRequest || token !== authStore.token) return
    products.value = next
    if (categoryResponse?.data?.status_code === 0 && Array.isArray(categoryResponse.data.data)) {
      categoryRows.value = categoryResponse.data.data
      categoryDirectoryLoaded.value = true
    }
    loadFailed.value = false
    initialLoading.value = false
    syncCategoryFromRoute()
  } catch {
    if (disposed || request !== productRequest || token !== authStore.token) return
    products.value = []
    loadFailed.value = true
  } finally {
    if (!disposed && request === productRequest) {
      initialLoading.value = false
      refreshing.value = false
    }
  }
}
watch(() => authStore.token, () => {
  products.value = []
  initialLoading.value = true
  void refreshProducts()
})
useOfferExpiry(
  () => products.value.map(p => p.timed_offer && offerDeadline(p.timed_offer)),
  () => {
    for (const product of products.value) {
      if (!product.timed_offer || offerDeadline(product.timed_offer) > Date.now()) continue
      product.effective_price_amount = product.timed_offer.regular
      product.promotion_price_amount = undefined
      product.timed_offer = undefined
    }
    void refreshProducts()
  },
)
const refreshOnFocus = () => {
  if (document.visibilityState === 'visible') void refreshProducts()
}
const copyWechat = async () => {
  try {
    await navigator.clipboard.writeText(supportWechat.value)
    copyMessage.value = t('shopUi.wechatCopied')
  } catch {
    copyMessage.value = t('shopUi.wechatCopyFailed')
  }
  if (copyTimer) clearTimeout(copyTimer)
  copyTimer = setTimeout(() => {
    copyMessage.value = ''
  }, 3000)
}
const catalogSeoDescription = computed(() => {
  if (isPro100Page.value) return pro100.seoDescription
  if (isRechargePage.value) return gptRecharge.value.seoDescription
  if (!catalogOnly) return undefined
  if (!currentCategory.value) return pageDescription(appStore.isResellerTenant ? 'resellerProducts' : 'products')
  const saved = seoText(currentCategory.value.seo_meta?.description, appStore.locale)
  const name = categoryHeading.value || ''
  return needsDescription(saved, name) ? catalogDescription(name, orderedProducts.value.map(productTitle)) : saved
})
usePageSeo({
  title: () => isPro100Page.value ? pro100.seoTitle : isRechargePage.value ? gptRecharge.value.seoTitle : catalogOnly ? (seoText(currentCategory.value?.seo_meta?.title, appStore.locale) || categoryHeading.value || t('shopUi.productsTitle')) : undefined,
  description: () => catalogSeoDescription.value,
  image: () => seoText(currentCategory.value?.seo_meta?.og_image, appStore.locale) || currentCategory.value?.icon || '',
  imageWidth: () => Number(currentCategory.value?.seo_meta?.og_image_width) || 0,
  imageHeight: () => Number(currentCategory.value?.seo_meta?.og_image_height) || 0,
  imageAlt: () => guideTitle.value || (catalogOnly ? (categoryHeading.value || t('shopUi.productsTitle')) : heroText('heroTitle') + heroText('heroAccent')),
  canonicalPath: () => isPro100Page.value ? pro100.path : currentCategory.value?.slug ? '/categories/' + currentCategory.value.slug : catalogOnly ? route.path : '/',
})
useHead(() => {
  if (!catalogOnly && !appStore.isResellerTenant) {
    const origin = String(appStore.config?.brand?.site_url || window.location.origin).replace(/\/+$/, '')
    return { script: [{ key: 'home-page', type: 'application/ld+json', innerHTML: schemaJSON({
      '@context': 'https://schema.org', '@type': 'WebPage', name: heroText('heroTitle') + heroText('heroAccent'),
      url: origin + '/', description: seoText(appStore.config?.seo?.description, appStore.locale), inLanguage: appStore.locale,
      isPartOf: { '@id': origin + '/#website' }, about: { '@id': origin + '/#organization' },
    }) }] }
  }
  if (!catalogOnly || initialLoading.value || loadFailed.value) return { script: [] }
  const origin = String(appStore.config?.brand?.site_url || window.location.origin).replace(/\/+$/, '')
  const items = orderedProducts.value
  const schema = {
    '@context': 'https://schema.org', '@type': 'CollectionPage', name: guideTitle.value || (seoText(currentCategory.value?.seo_meta?.title, appStore.locale) || categoryHeading.value || t('shopUi.productsTitle')),
    description: catalogSeoDescription.value, url: origin + (isPro100Page.value ? pro100.path : route.path),
    mainEntity: { '@type': 'ItemList', itemListElement: items.map((product, index) => ({
      '@type': 'ListItem', position: index + 1, name: productTitle(product), url: `${origin}/products/${encodeURIComponent(product.slug)}`,
    })) },
  }
  return { script: [{ key: 'category-schema', type: 'application/ld+json', innerHTML: JSON.stringify(schema).replace(/</g, '\\u003c') }] }
})
onMounted(() => {
  void refreshProducts()
  refreshTimer = setInterval(refreshOnFocus, 60000)
  window.addEventListener('focus', refreshOnFocus)
  document.addEventListener('visibilitychange', refreshOnFocus)
})
onUnmounted(() => {
  disposed = true
  if (refreshTimer) clearInterval(refreshTimer)
  if (copyTimer) clearTimeout(copyTimer)
  window.removeEventListener('focus', refreshOnFocus)
  document.removeEventListener('visibilitychange', refreshOnFocus)
})
</script>

<style scoped>
.storefront { max-width: 1240px; margin: 0 auto; padding: 122px 32px 48px; color: var(--ui-text-primary); }
.storefront-products { padding-top: 108px; min-height: 72vh; }
.storefront-products .catalog-toolbar { padding-top: 0; border-top: 0; }
.storefront a { text-decoration: none; }
.storefront :is(a, button, input, select):focus-visible { outline: 2px solid var(--ui-success); outline-offset: 4px; }
.storefront button, .storefront a { touch-action: manipulation; }
.skip-link { position: fixed; top: -100px; left: 20px; z-index: 100; padding: 12px; background: var(--ui-bg-elevated); }
.skip-link:focus { top: 12px; }
.store-hero { display: grid; grid-template-columns: 1.25fr 1fr; gap: 72px; align-items: center; padding-bottom: 48px; }
.hero-copy .commerce-eyebrow { display: flex; align-items: center; gap: 7px; margin-bottom: 22px; }
.hero-dot { height: 6px; width: 6px; border-radius: 50%; background: var(--ui-success); }
.hero-copy h1 { font-size: clamp(32px, 4vw, 52px); letter-spacing: -.04em; line-height: 1.38; font-weight: 750; }
.hero-copy h1 span { color: var(--ui-success); }
.hero-description { margin-top: 20px; color: var(--ui-text-muted); font-size: 14px; max-width: 435px; line-height: 1.9; }
.hero-actions { display: flex; align-items: center; gap: 25px; margin-top: 30px; flex-wrap: wrap; }
.store-button { display: inline-flex; align-items: center; justify-content: center; gap: 16px; border: 1px solid var(--ui-border-strong); background: var(--ui-bg-elevated); color: var(--ui-text-primary); border-radius: 9px; min-height: 44px; padding: 10px 18px; font-size: 12px; font-weight: 600; cursor: pointer; transition: background .2s; }
.store-button:hover { background: var(--ui-bg-soft); }
.store-button.is-primary { color: var(--ui-text-on-accent); background: var(--ui-accent); border-color: var(--ui-accent); }
.store-button.is-primary:hover { background: var(--ui-accent-hover); }
.store-button:disabled { color: var(--ui-text-muted); background: var(--ui-bg-muted); border-color: var(--ui-border); cursor: not-allowed; }
.store-text-link { display: inline-flex; align-items: center; justify-content: center; gap: 6px; font-size: 12px; color: var(--ui-text-secondary); white-space: nowrap; }
.store-text-link:hover { color: var(--ui-success); }
.hero-guide { background: #263e2e; color: #edf3e9; border-radius: 20px; padding: 28px 30px 24px; }
.hero-guide-heading { display: flex; gap: 9px; align-items: center; font-size: 13px; padding-bottom: 20px; border-bottom: 1px solid #ffffff21; }
.guide-caption { margin-left: auto; color: #b5c8b6; font-size: 9px; letter-spacing: .03em; }
.hero-guide h2 { font-size: 16px; margin: 24px 0 18px; font-weight: 600; line-height: 1.6; }
.hero-flow { list-style: none; padding: 0; display: grid; gap: 15px; }
.hero-flow li { display: flex; align-items: center; gap: 15px; }
.hero-flow-number { flex-shrink: 0; display: flex; align-items: center; justify-content: center; height: 31px; width: 31px; border: 1px solid #9fbc9a55; border-radius: 9px; font-size: 11px; color: #bfd3b4; font-variant-numeric: tabular-nums; }
.hero-flow strong { font-size: 12px; font-weight: 500; }
.hero-flow p { font-size: 10px; color: #b5c8b6; margin-top: 2px; }
.hero-flow li:last-child { border-top: 1px solid #ffffff21; padding-top: 16px; margin-top: 1px; }
.hero-flow li:last-child .hero-flow-number { background: #c9deb9; color: #263e2e; border-color: transparent; }
.hero-flow li:last-child > svg { margin-left: auto; color: #c9deb9; }
.catalog-section { scroll-margin-top: 100px; outline: none; }
.catalog-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 25px; padding-top: 32px; border-top: 1px solid var(--ui-border); margin-bottom: 28px; }
.catalog-toolbar .commerce-eyebrow { margin-bottom: 8px; }
.catalog-title { font-size: 25px; font-weight: 700; }
.mobile-recharge-link { display: none; }
.catalog-title span { font-size: 10px; font-weight: 400; color: var(--ui-text-muted); margin-left: 16px; vertical-align: middle; }
.catalog-search { display: flex; align-items: center; gap: 10px; border: 1px solid var(--ui-border); background: var(--ui-bg-elevated); padding: 12px 14px; border-radius: 9px; color: var(--ui-text-muted); width: 290px; }
.catalog-search input { width: 100%; min-width: 0; background: transparent; font-size: 12px; border: none; outline: none; color: var(--ui-text-primary); }
.catalog-search:focus-within { outline: 2px solid var(--ui-success); outline-offset: 2px; }
.catalog-shell { display: grid; grid-template-columns: 175px minmax(0, 1fr); gap: 30px; }
.catalog-sidebar { position: sticky; top: 100px; align-self: start; max-height: calc(100dvh - 124px); overflow-y: auto; }
.catalog-sidebar h3 { font-size: 12px; font-weight: 500; color: var(--ui-text-muted); margin-bottom: 12px; }
.category-nav { display: grid; gap: 5px; }
.category-nav button { border: 0; background: transparent; color: var(--ui-text-secondary); padding: 12px 13px; border-radius: 8px; cursor: pointer; text-align: left; display: flex; align-items: center; justify-content: space-between; font-size: 13px; gap: 10px; overflow-wrap: anywhere; }
.category-nav button > svg { flex-shrink: 0; }
.category-nav button:hover { background: var(--ui-bg-muted); }
.category-nav button.active { color: var(--ui-text-on-accent); background: var(--ui-accent); font-weight: 600; }
.category-nav button span { font-size: 10px; opacity: .7; }
.purchase-help { border-top: 1px solid var(--ui-border); margin-top: 28px; padding-top: 24px; }
.purchase-help > svg { color: var(--ui-success); margin-bottom: 14px; }
.purchase-help h3 { color: var(--ui-text-primary); font-size: 12px; font-weight: 600; }
.purchase-help p { font-size: 11px; color: var(--ui-text-muted); line-height: 1.85; margin-bottom: 20px; }
.purchase-help > span { display: block; font-size: 10px; color: var(--ui-text-muted); }
.wechat-copy { display: flex; gap: 8px; align-items: center; border: none; background: transparent; padding: 4px 0; color: var(--ui-text-primary); font-size: 14px; cursor: pointer; font-weight: 600; word-break: break-all; }
.catalog-main { min-width: 0; }
.recharge-intro { margin-bottom: 20px; font-size: 14px; line-height: 1.85; color: var(--ui-text-primary); }
.recharge-guide { margin-top: 32px; scroll-margin-top: 100px; }
.catalog-group + .catalog-group { margin-top: 32px; }
.catalog-group-heading { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px; margin: 0 0 16px; }
.catalog-group-heading h3 { min-width: 0; font-size: 18px; font-weight: 700; overflow-wrap: anywhere; }
.catalog-group-heading h3 span { display: block; margin-top: 4px; font-size: 12px; font-weight: 500; color: var(--ui-text-muted); }
.delivery-notice { display: flex; align-items: flex-start; gap: 8px; color: var(--ui-text-muted); font-size: 12px; line-height: 1.7; margin-bottom: 16px; }
.delivery-notice > svg { color: var(--ui-success); flex-shrink: 0; }
.product-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 18px; }
.product-grid + .codex-credits, .product-grid + .product-grid { margin-top: 32px; }
.catalog-note { font-size: 10px; color: var(--ui-text-muted); margin: 20px 0 0; }
.catalog-empty { border: 1px dashed var(--ui-border-strong); border-radius: 13px; padding: 60px 24px; display: flex; align-items: center; flex-direction: column; gap: 14px; color: var(--ui-text-muted); text-align: center; }
.catalog-empty h3 { font-size: 18px; color: var(--ui-text-primary); }
.catalog-empty p { font-size: 12px; }
.product-skeleton { border-radius: 13px; border: 1px solid var(--ui-border); background: var(--ui-bg-elevated); overflow: hidden; }
.product-skeleton div { aspect-ratio: 5/3; background: var(--ui-bg-muted); }
.product-skeleton p { background: var(--ui-bg-soft); height: 16px; margin: 16px; }
.order-lookup { background: var(--ui-bg-muted); border-radius: 16px; padding: 28px 32px; display: flex; align-items: center; justify-content: space-between; gap: 32px; margin-top: 48px; }
.lookup-copy .commerce-eyebrow { margin-bottom: 10px; }
.lookup-copy h2 { font-size: 23px; font-weight: 650; }
.lookup-copy > p:last-child { font-size: 12px; color: var(--ui-text-muted); margin-top: 10px; line-height: 1.8; }
.lookup-actions { display: flex; gap: 10px; flex-shrink: 0; }
.store-service-note { margin: 24px 0 0; text-align: center; color: var(--ui-text-muted); font-size: 10px; display: flex; align-items: center; justify-content: center; gap: 6px; }
.store-service-note svg { color: var(--ui-success); }
@media (max-width: 1050px) {
  .store-hero { gap: 36px; grid-template-columns: 1fr 1fr; }
  .hero-guide { padding: 24px; }
  .guide-caption { display: none; }
  .product-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .catalog-shell { grid-template-columns: 155px minmax(0, 1fr); gap: 24px; }
  .order-lookup { padding: 26px; gap: 20px; }
}
@media (max-width: 767px) {
  .storefront { padding: 102px 18px 32px; }
  .store-hero { grid-template-columns: 1fr; gap: 30px; padding-bottom: 30px; }
  .hero-copy h1 { font-size: 34px; }
  .hero-copy .commerce-eyebrow { margin-bottom: 16px; }
  .hero-description { font-size: 13px; margin-top: 14px; }
  .hero-actions { margin-top: 22px; gap: 20px; }
  .hero-guide { padding: 22px; border-radius: 14px; }
  .hero-guide-heading { padding-bottom: 14px; }
  .guide-caption { display: block; }
  .hero-guide h2 { margin: 17px 0; font-size: 15px; }
  .hero-flow { grid-template-columns: 1fr 1fr; gap: 20px 12px; }
  .hero-flow li { align-items: flex-start; gap: 9px; }
  .hero-flow li:last-child { margin: 0; padding: 0; border: 0; }
  .hero-flow li:last-child > svg { display: none; }
  .hero-flow strong { font-size: 11px; }
  .hero-flow p { font-size: 9px; }
  .hero-flow-number { height: 27px; width: 27px; border-radius: 7px; }
  .catalog-toolbar { flex-direction: column; align-items: stretch; gap: 18px; padding-top: 26px; margin-bottom: 18px; }
  .catalog-title { font-size: 23px; }
  .catalog-search { width: 100%; }
  .catalog-shell { display: block; }
  .catalog-sidebar { position: static; max-height: none; overflow: visible; }
  .catalog-sidebar > h3, .purchase-help { display: none; }
  .category-nav { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 18px; }
  .category-nav button { max-width: 100%; min-height: 40px; padding: 10px 13px; white-space: normal; font-size: 12px; }
  .category-nav button > svg { display: none; }
  .delivery-notice { font-size: 12px; align-items: flex-start; margin-bottom: 15px; }
  .delivery-notice svg { margin-top: 3px; }
  .product-grid { gap: 12px; }
  .order-lookup { margin-top: 30px; padding: 23px; flex-direction: column; align-items: stretch; }
  .lookup-copy h2 { font-size: 22px; }
  .lookup-actions .store-button { flex: 1; gap: 8px; }
  .store-service-note { font-size: 9px; }
}
/* Leave the approved full-character scene visible beneath the mobile actions. */
@media (max-width: 767px) and (orientation: portrait) {
  .hero-guide { margin-top: 260px; }
}
@media (max-width: 479px) {
  .product-grid { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 360px) { .hero-copy h1 { font-size: 29px; } .guide-caption { display: none; } }
</style>
