<template>
  <div
    class="commerce-page product-detail-page min-h-screen bg-background text-foreground pt-24 pb-16">
    <div class="container mx-auto px-4">
      <!-- Loading Skeleton -->
      <div v-if="loading" class="space-y-8">
        <div class="h-5 w-48 rounded theme-skeleton"></div>
        <div class="grid grid-cols-1 lg:grid-cols-2 gap-0 bg-card border rounded-3xl overflow-hidden">
          <div class="p-4 md:p-8 bg-secondary border-r">
            <div class="h-[300px] md:h-[500px] rounded-xl theme-skeleton"></div>
            <div class="mt-4 flex gap-3 overflow-hidden">
              <div v-for="i in 4" :key="i" class="w-16 h-16 rounded-lg theme-skeleton shrink-0"></div>
            </div>
          </div>
          <div class="p-6 md:p-12 space-y-6">
            <div class="h-3 w-24 rounded theme-skeleton"></div>
            <div class="h-10 w-3/4 rounded theme-skeleton"></div>
            <div class="flex gap-2">
              <div class="h-6 w-16 rounded-full theme-skeleton"></div>
              <div class="h-6 w-16 rounded-full theme-skeleton"></div>
              <div class="h-6 w-16 rounded-full theme-skeleton"></div>
            </div>
            <div class="h-14 w-48 rounded theme-skeleton"></div>
            <div class="h-4 w-full rounded theme-skeleton"></div>
            <div class="h-4 w-2/3 rounded theme-skeleton"></div>
            <div class="flex gap-4 mt-8">
              <div class="h-14 flex-1 rounded-xl theme-skeleton"></div>
              <div class="h-14 flex-1 rounded-xl theme-skeleton"></div>
            </div>
          </div>
        </div>
      </div>

      <!-- Product Content -->
      <div v-else-if="product">
        <BreadcrumbNav
          class="mb-8"
          :items="[
            { label: t('nav.home'), to: '/' },
            { label: t('nav.products'), to: '/products' },
            { label: getLocalizedText(product.title) },
          ]"
        />

        <CheckoutSteps class="mb-8" current-step="cart" />

        <!-- Main Info Card -->
        <div class="product-overview">
          <div class="product-overview-layout" :class="{ 'gemini-account': geminiOptions }">
            <div class="product-media-panel">
              <RouterLink v-if="geminiOptions" :to="geminiCategory" class="gemini-art" :aria-label="categoryName">
                <img :src="images[0]" :alt="getLocalizedText(product.title)" width="263" height="263" />
              </RouterLink>
              <ProductImageGallery v-else
                class="desktop-product-gallery"
                :images="images"
                :current-image="currentImage"
                :product-title="getLocalizedText(product.title)"
                @update:current-image="currentImage = $event"
              />
              <div class="product-media-copy">
                <section v-if="getLocalizedText(product.description)" class="product-description">
                  <h2>{{ t('productDetail.description') }}</h2>
                  <p v-if="geminiOptions" class="gemini-intro">{{ getLocalizedText(product.description).split('。').join('。\n').trim() }}</p>
                  <p v-else>{{ getLocalizedText(product.description) }}</p>
                </section>
                <ProductPurchaseGuide :slug="product.slug" :aliases="product.slug_aliases" hide-redemption class="product-conditions product-conditions-desktop" />
              </div>
            </div>

            <!-- Product Info (Right) -->
            <div class="product-purchase-panel">
              <div class="product-purchase-summary">
                <RouterLink v-if="geminiOptions" :to="geminiCategory" class="gemini-mobile-logo" :aria-label="categoryName">
                  <img :src="images[0]" :alt="getLocalizedText(product.title)" width="59" height="59" />
                </RouterLink>
                <div v-else-if="categoryName || product.tags?.length" class="product-meta">
                <div v-if="categoryName" class="text-xs uppercase tracking-wider text-muted-foreground">
                  {{ t('productDetail.categoryLabel') }} · <RouterLink v-if="product.category?.slug" :to="`/categories/${encodeURIComponent(product.category.slug)}`" class="underline">{{ categoryName }}</RouterLink><span v-else>{{ categoryName }}</span>
                </div>

                <div v-if="product.tags && product.tags.length > 0" class="mb-4 flex flex-wrap gap-2">
                  <Badge
                    v-for="(tag, index) in product.tags"
                    :key="index"
                    variant="neutral"
                  >
                    {{ tag }}
                  </Badge>
                </div>

                </div>
                <h1 class="product-title text-foreground">
                  {{ getLocalizedText(product.title) }}
                </h1>

                <div class="mb-6 flex flex-wrap items-center gap-2">
                  <Badge :variant="product.purchase_type === 'guest' ? 'warning' : 'success'">
                    <UserPlus v-if="product.purchase_type === 'guest'" class="h-3 w-3" />
                    <Lock v-else class="h-3 w-3" />
                    {{ getPurchaseTypeLabel(product.purchase_type) }}
                  </Badge>

                  <Badge :variant="product.fulfillment_type === 'auto' ? 'info' : 'neutral'">
                    <Zap v-if="product.fulfillment_type === 'auto'" class="h-3 w-3" />
                    <Pencil v-else class="h-3 w-3" />
                    {{ getFulfillmentTypeLabel(product.fulfillment_type) }}
                  </Badge>

                  <Badge v-if="!contactFirst" :variant="getStockBadgeVariant(product.stock_status)">
                    {{ getStockStatusLabel(product) }}
                  </Badge>
                </div>

                <ProductImageGallery v-if="!geminiOptions" class="mobile-product-gallery" :images="images" :current-image="currentImage" :product-title="getLocalizedText(product.title)" @update:current-image="currentImage = $event" />
                <section v-if="geminiOptions" class="gemini-picker" aria-labelledby="gemini-pick">
                  <div class="gemini-heading">
                    <h2 id="gemini-pick">{{ t('productDetail.skuTitle') }}</h2>
                    <span>实付成品号</span><span class="gemini-unit">单价</span>
                  </div>
                  <div class="gemini-choices">
                    <button v-for="option in geminiOptions" :key="option.id" type="button"
                      class="gemini-choice" :class="{ 'gemini-web': option.web }"
                      :aria-pressed="option.id === selectedSkuId" :data-sku="option.id"
                      :disabled="!isSkuPurchasable(option.sku)" @click="selectedSkuId = option.id">
                      <span class="gemini-radio" aria-hidden="true">
                        <svg v-if="option.id === selectedSkuId" viewBox="0 0 16 16" width="13" height="13" fill="none">
                          <path d="M3.3 8.3 6.5 11.4 12.8 4.9" stroke="white" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
                        </svg>
                      </span>
                      <span class="gemini-name">
                        <b>{{ option.edition }}</b><small>{{ option.detail }}</small>
                        <span class="gemini-small">{{ option.compact }}</span>
                        <small v-if="option.sku.stock_status !== 'unlimited' || !isSkuPurchasable(option.sku)" class="gemini-stock">{{ skuStockText(option.sku) }}</small>
                      </span>
                      <strong>¥{{ option.amount }}</strong>
                    </button>
                  </div>
                  <p v-if="requiresSKUSelection" class="mt-2 text-xs text-amber-700">{{ t('productDetail.skuRequired') }}</p>
                </section>
                <div v-else class="product-price-options" :class="{ 'sale-detail': offer }" :data-sale-protected="offer ? '' : undefined">
                <SaleStrip v-if="offer" :offer="offer" detail />
                <div v-if="pricedSku?.price_unavailable" class="product-price">{{ t('timedOffer.unavailable') }}</div>
                <div v-else-if="offer" class="product-price">
                  <div class="sale-label">
                    {{ t('timedOffer.' + offer.audience) }}
                    <span class="sale-saved">{{ t('timedOffer.save') }} {{ saleSaving(offer.regular, offerPrice, siteCurrency) }}</span>
                  </div>
                  <div class="sale-amounts">
                    <strong>{{ saleMoney(offerPrice, siteCurrency, true) }}</strong>
                    <del>{{ saleMoney(offer.regular, siteCurrency, true) }}</del>
                  </div>
                </div>
                <div v-else class="product-price" ref="priceSection">
                  <div class="mb-3 flex flex-wrap items-center gap-2">
                    <span class="text-sm text-muted-foreground">{{ t('products.price') }}</span>
                    <Badge v-if="(selectedSku && hasSkuPromotionPrice(selectedSku)) || (!selectedSku && hasPromotionPrice(product))" variant="danger">
                      {{ t('products.promotionTag') }}
                    </Badge>
                    <Badge v-if="showSelectedSkuMemberBadge" variant="warning">
                      {{ t('products.memberPriceTag') }}
                    </Badge>
                    <Badge v-if="hasSelectedSkuWholesalePrice" variant="success">
                      {{ t('products.wholesaleTag') }}
                    </Badge>
                  </div>
                  <div v-if="selectedSku && hasSelectedSkuWholesalePrice" class="space-y-2">
                    <div class="flex flex-wrap items-end gap-4">
                      <span
                        class="theme-price-lg"
                        :class="selectedSkuWholesaleFinalIsMember ? 'text-amber-600 dark:text-amber-300' : 'text-emerald-600 dark:text-emerald-300'"
                      >
                        {{ formatPrice(selectedSkuWholesaleFinalPrice!, siteCurrency) }}
                      </span>
                      <span class="theme-price-original">
                        {{ formatPrice(selectedSku.price_amount, siteCurrency) }}
                      </span>
                    </div>
                    <p
                      class="text-sm font-medium"
                      :class="selectedSkuWholesaleFinalIsMember ? 'text-amber-600 dark:text-amber-300' : 'text-emerald-600 dark:text-emerald-300'"
                    >
                      {{ selectedSkuWholesaleFinalIsMember ? t('products.memberPriceTag') : t('products.wholesaleTag') }} ·
                      {{ t('products.saveAmount') }} {{ formatPrice(Number(selectedSku.price_amount) - Number(selectedSkuWholesaleFinalPrice), siteCurrency) }}
                    </p>
                  </div>
                  <!-- 选中 SKU 且有促销价 -->
                  <div v-else-if="selectedSku && hasSkuPromotionPrice(selectedSku)" class="space-y-2">
                    <div class="flex flex-wrap items-end gap-4">
                      <span v-if="selectedSkuPromotionFinalIsMember" class="theme-price-lg text-amber-600 dark:text-amber-300">
                        {{ formatPrice(selectedSkuPromotionFinalPrice!, siteCurrency) }}
                      </span>
                      <span v-else class="theme-price-lg text-rose-600 dark:text-rose-300">
                        {{ formatPrice(selectedSkuPromotionPrice!, siteCurrency) }}
                      </span>
                      <span class="theme-price-original">
                        {{ formatPrice(selectedSku.price_amount, siteCurrency) }}
                      </span>
                    </div>
                    <p v-if="selectedSkuPromotionFinalIsMember" class="text-sm font-medium text-amber-600 dark:text-amber-300">
                      {{ t('products.memberPriceTag') }} · {{ t('products.saveAmount') }} {{ formatPrice(Number(selectedSku.price_amount) - Number(selectedSkuPromotionFinalPrice), siteCurrency) }}
                    </p>
                    <p v-else class="text-sm font-medium text-rose-500 dark:text-rose-300">
                      {{ t('products.saveAmount') }} {{ formatPrice(getSkuPromotionSaveAmount(selectedSku), siteCurrency) }}
                    </p>
                  </div>
                  <!-- 选中 SKU 有会员价但无促销价 -->
                  <div v-else-if="selectedSku && hasMemberPrice" class="space-y-2">
                    <div class="flex flex-wrap items-end gap-4">
                      <span class="theme-price-lg text-amber-600 dark:text-amber-300">
                        {{ formatPrice(selectedSkuMemberPrice!, siteCurrency) }}
                      </span>
                      <span class="theme-price-original">
                        {{ formatPrice(selectedSku.price_amount, siteCurrency) }}
                      </span>
                    </div>
                    <p class="text-sm font-medium text-amber-600 dark:text-amber-300">
                      {{ t('products.memberPriceTag') }} · {{ t('products.saveAmount') }} {{ formatPrice(Number(selectedSku.price_amount) - selectedSkuMemberPrice!, siteCurrency) }}
                    </p>
                  </div>
                  <!-- 选中 SKU 但无促销价也无会员价 -->
                  <div v-else-if="selectedSku" class="flex items-end gap-4">
                    <span class="theme-price-lg text-primary">
                      {{ formatPrice(selectedSku.price_amount, siteCurrency) }}
                    </span>
                  </div>
                  <!-- 未选 SKU，产品级有促销价 -->
                  <div v-else-if="hasPromotionPrice(product)" class="space-y-2">
                    <div class="flex flex-wrap items-end gap-4">
                      <span class="theme-price-lg text-rose-600 dark:text-rose-300">
                        {{ formatPrice(getPromotionPriceAmount(product), siteCurrency) }}
                      </span>
                      <span class="theme-price-original">
                        {{ formatPrice(product.price_amount, siteCurrency) }}
                      </span>
                    </div>
                    <p class="text-sm font-medium text-rose-500 dark:text-rose-300">
                      {{ t('products.saveAmount') }} {{ formatPrice(getPromotionSaveAmount(product), siteCurrency) }}
                    </p>
                  </div>
                  <!-- 未选 SKU，无促销 -->
                  <div v-else class="flex items-end gap-4">
                    <span class="theme-price-lg text-primary">
                      {{ formatPrice(product.price_amount, siteCurrency) }}
                    </span>
                  </div>
                </div>

                <div v-if="!contactFirst && activeSkus.length" class="product-skus">
                  <h2 class="mb-3 text-sm font-bold uppercase tracking-widest text-muted-foreground">
                    {{ t('productDetail.skuTitle') }}
                  </h2>
                  <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <button
                      v-for="sku in activeSkus"
                      :key="sku.id"
                      type="button"
                      class="flex flex-col items-start rounded-xl border px-3 py-2 text-sm transition-all min-h-[44px]"
                      :class="[
                        normalizeSkuId(sku.id) === selectedSkuId ? 'border-primary/40 bg-primary/10 ring-1 ring-primary/30' : 'border bg-secondary text-foreground',
                        isSkuPurchasable(sku) ? 'hover:-translate-y-0.5' : 'cursor-not-allowed opacity-55 border-dashed',
                      ]"
                      :disabled="!isSkuPurchasable(sku)"
                      @click="selectedSkuId = normalizeSkuId(sku.id)"
                    >
                      <span class="font-semibold leading-tight">{{ skuDisplayText(sku) }}</span>
                      <span
                        class="mt-1 rounded-full border px-2 py-0.5 text-[11px]"
                        :class="skuStockBadgeClass(sku)"
                      >
                        {{ skuStockText(sku) }}
                      </span>
                    </button>
                  </div>
                  <p v-if="requiresSKUSelection" class="mt-2 text-xs text-amber-500">
                    {{ t('productDetail.skuRequired') }}
                  </p>
                </div>
                </div>

                <!-- 批发价规则展示 -->
                <div v-if="selectedSkuWholesaleRules.length" class="mb-8 rounded-xl border border-emerald-200 bg-emerald-50/50 px-4 py-3 dark:border-emerald-800/50 dark:bg-emerald-950/20">
                  <h2 class="mb-2 flex items-center gap-1.5 text-sm font-bold text-emerald-700 dark:text-emerald-300">
                    {{ t('products.wholesaleRulesTitle') }}
                  </h2>
                  <div class="flex flex-wrap gap-2">
                    <Badge v-for="tier in selectedSkuWholesaleRules" :key="`${tier.sku_id || tier.sku_code || 'all'}-${tier.min_quantity}`" variant="success" class="rounded-full px-3 py-1 font-medium">
                      {{ formatWholesaleTier(tier) }}
                    </Badge>
                  </div>
                </div>

                <!-- 活动规则展示 -->
                <div v-if="hasPromotionRules(product)" class="mb-8 rounded-xl border border-orange-200 dark:border-orange-800/50 bg-orange-50/50 dark:bg-orange-950/20 px-4 py-3">
                  <h2 class="mb-2 text-sm font-bold text-orange-700 dark:text-orange-300 flex items-center gap-1.5">
                    <Tag class="w-4 h-4" />
                    {{ t('products.promotionRulesTitle') }}
                  </h2>
                  <ul class="space-y-1">
                    <li v-for="rule in getPromotionRules(product)" :key="rule.id" class="text-sm text-orange-600 dark:text-orange-300/90 flex items-center gap-1.5">
                      <span class="w-1 h-1 rounded-full bg-orange-400 dark:bg-orange-500 shrink-0"></span>
                      <span>{{ formatPromotionRule(rule) }}</span>
                    </li>
                  </ul>
                </div>



              </div>

              <section v-if="getLocalizedText(product.description)" class="mobile-product-description ocean-reading-surface product-description">
                <h2><FileText :size="19" />{{ t('productDetail.description') }}</h2>
                <p>{{ getLocalizedText(product.description) }}</p>
              </section>
              <ProductPurchaseGuide :slug="product.slug" :aliases="product.slug_aliases" hide-redemption class="product-conditions product-conditions-mobile ocean-reading-surface" />

              <ProductRedemptionGuide :slug="product.slug" :aliases="product.slug_aliases" class="product-delivery-note ocean-reading-surface" />

              <!-- Quantity Selector -->
                <div v-if="!contactFirst" class="product-quantity">
                  <h2 class="mb-3 text-sm font-bold uppercase tracking-widest text-muted-foreground">
                    {{ t('productDetail.quantity') }}
                  </h2>
                  <div class="flex items-center rounded-lg border overflow-hidden w-fit">
                    <button
                      type="button"
                      class="w-10 h-10 flex items-center justify-center text-muted-foreground hover:bg-muted transition-colors disabled:opacity-30"
                      :aria-label="t('productDetail.decreaseQuantity')"
                      :disabled="quantity <= quantityEffectiveMin"
                      @click="quantity = Math.max(quantityEffectiveMin, quantity - 1)"
                    >
                      <Minus class="w-4 h-4" :stroke-width="2.5" />
                    </button>
                    <input
                      type="text"
                      inputmode="numeric"
                      :aria-label="t('productDetail.quantity')"
                      class="w-14 h-10 text-center text-sm font-semibold text-foreground border-x bg-transparent outline-none tabular-nums [appearance:textfield] [&::-webkit-outer-spin-button]:appearance-none [&::-webkit-inner-spin-button]:appearance-none"
                      :value="quantity"
                      @change="handleQuantityInput($event)"
                      @keydown.enter.prevent="($event.target as HTMLInputElement)?.blur()"
                    />
                    <button
                      type="button"
                      class="w-10 h-10 flex items-center justify-center text-muted-foreground hover:bg-muted transition-colors disabled:opacity-30"
                      :aria-label="t('productDetail.increaseQuantity')"
                      :disabled="quantityEffectiveLimit !== null && quantity >= quantityEffectiveLimit"
                      @click="quantity = quantity + 1"
                    >
                      <Plus class="w-4 h-4" :stroke-width="2.5" />
                    </button>
                  </div>
                  <div v-if="geminiOptions && geminiTotal" class="gemini-sum" aria-live="polite">
                    <span>合计</span><strong><small>¥</small>{{ geminiTotal }}</strong>
                  </div>
                </div>

              <!-- Purchase Actions (Desktop + original position) -->
              <div class="product-actions space-y-4">
                <Alert v-if="!contactFirst && cannotPurchaseReason" variant="destructive">
                  <AlertDescription class="font-semibold">{{ cannotPurchaseReason }}</AlertDescription>
                </Alert>
                <Alert v-if="purchaseWarning" class="border-warning/40 text-warning">
                  <AlertDescription class="font-semibold text-warning">{{ purchaseWarning }}</AlertDescription>
                </Alert>

                <div class="space-y-3">
                  <ProductContactButton v-if="contactFirst" class="w-full h-12" />
                  <Button v-else-if="requiresLogin" class="w-full h-12 font-bold" @click="goLogin">
                    {{ t('productDetail.loginToBuy') }}
                  </Button>
                  <div v-else class="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <OceanPurchaseButton action="buy" :disabled="!canPurchase" @click="buyNow">
                      {{ t('productDetail.buyNow') }}
                    </OceanPurchaseButton>
                    <OceanPurchaseButton action="cart" :disabled="!canPurchase" @click="addToCart">
                      {{ t('productDetail.addToCart') }}
                    </OceanPurchaseButton>
                  </div>
                </div>

              </div>
              <ProductInvoiceNotice />
            </div>
          </div>
        </div>

        <!-- Details Content Card -->
        <div v-if="product.content" class="product-full-details">
          <h2
            class="text-2xl font-bold mb-8 text-foreground flex items-center gap-3 border-b pb-6">
            <span class="w-1.5 h-8 bg-primary rounded-full"></span>
            {{ t('productDetail.details') }}
          </h2>
          <ProductDetailContent :html="readingContent" />
        </div>

        <!-- Related Posts -->
        <GrokRelatedProducts :product="product" />
        <section v-if="relatedPosts.length"
          class="bg-card backdrop-blur-xl border rounded-3xl overflow-hidden mb-12 p-6 md:p-8 lg:p-12 relative">
          <h2 class="text-2xl font-bold text-foreground mb-8 flex items-center gap-3 border-b pb-6">
            <span class="w-1.5 h-8 bg-primary rounded-full"></span>
            {{ t('productDetail.relatedPosts') }}
          </h2>
          <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5">
            <router-link
              v-for="rp in relatedPosts"
              :key="rp.id"
              :to="`/blog/${rp.slug}`"
              class="group bg-card backdrop-blur-md border rounded-2xl overflow-hidden hover:shadow-xl hover:-translate-y-0.5 transition-all flex flex-col"
            >
              <div v-if="rp.thumbnail" class="h-32 overflow-hidden relative">
                <img :src="getImageUrl(rp.thumbnail)" :alt="getLocalizedText(rp.title)" loading="lazy"
                  class="h-full w-full object-cover transition-transform group-hover:scale-110" />
              </div>
              <div class="p-5 flex flex-col flex-1">
                <h3 class="font-semibold text-foreground line-clamp-2 mb-2">{{ getLocalizedText(rp.title) }}</h3>
                <p v-if="rp.summary" class="text-sm text-muted-foreground line-clamp-2 leading-relaxed mb-3">
                  {{ getLocalizedText(rp.summary) }}
                </p>
                <time class="mt-auto text-xs text-muted-foreground font-mono">
                  {{ formatRelatedPostDate(rp.published_at) }}
                </time>
              </div>
            </router-link>
          </div>
        </section>

        <!-- Back Button -->
        <div class="mb-12 text-center">
          <router-link to="/products"
            class="inline-flex items-center space-x-2 text-muted-foreground hover:text-foreground transition-colors border-b border-transparent hover:border-current pb-1">
            <ArrowLeft class="w-5 h-5" />
            <span>{{ t('productDetail.backToProducts') }}</span>
          </router-link>
        </div>

        <!-- Mobile Fixed Purchase Bar -->
        <ProductMobileBar
          :contact-first="contactFirst"
          :visible="!!product && !loading"
          standalone
          :requires-login="requiresLogin"
          :can-purchase="canPurchase"
          :show-member-price="mobileBarShowMemberPrice"
          :member-price-display="mobileBarMemberPriceDisplay"
          :show-sku-promotion-price="mobileBarShowSkuPromotionPrice"
          :sku-promotion-price-display="mobileBarSkuPromotionPriceDisplay"
          :show-sku-price="mobileBarShowSkuPrice"
          :sku-price-display="geminiUnit ? formatPrice(geminiUnit, siteCurrency) : mobileBarSkuPriceDisplay"
          :show-product-promotion-price="mobileBarShowProductPromotionPrice"
          :product-promotion-price-display="mobileBarProductPromotionPriceDisplay"
          :product-price-display="mobileBarProductPriceDisplay"
          @add-to-cart="addToCart"
          @buy-now="buyNow"
          @go-login="goLogin"
        />
      </div>

      <!-- Error State -->
      <EmptyState
        v-else
        size="lg"
        icon="alert"
        :title="t('productDetail.notFound')"
      >
        <template #action>
          <Button class="rounded-full h-10" @click="loadProduct">
            <RotateCw />
            {{ t('errorBoundary.retry') }}
          </Button>
          <Button variant="secondary" as-child class="rounded-full h-10">
            <router-link to="/products">{{ t('productDetail.backToProducts') }}</router-link>
          </Button>
        </template>
      </EmptyState>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import SaleStrip from '../components/commerce/SaleStrip.vue'
import { saleMoney, saleSaving } from '../utils/timedOffer'
import ProductPurchaseGuide from '../components/product/ProductPurchaseGuide.vue'
import GrokRelatedProducts from '../components/product/GrokRelatedProducts.vue'
import OceanPurchaseButton from '../components/product/OceanPurchaseButton.vue'
import ProductContactButton from '../components/product/ProductContactButton.vue'
import ProductRedemptionGuide from '../components/product/ProductRedemptionGuide.vue'
import ProductInvoiceNotice from '../components/commerce/ProductInvoiceNotice.vue'
import CheckoutSteps from '../components/checkout/CheckoutSteps.vue'

import { useI18n } from 'vue-i18n'
import { ArrowLeft, FileText, Lock, Minus, Pencil, Plus, RotateCw, Tag, UserPlus, Zap } from 'lucide-vue-next'
import { getImageUrl } from '../utils/image'
import ProductDetailContent from '../components/product/ProductDetailContent.vue'
import { useProductDetail } from '../composables/useProductDetail'
import { useMediaQuery } from '@vueuse/core'
import { geminiAccountOptions, geminiAccountTotal } from '../utils/geminiAccount'
import './geminiAccount.css'
import ProductImageGallery from '../components/product/ProductImageGallery.vue'
import ProductMobileBar from '../components/product/ProductMobileBar.vue'
import BreadcrumbNav from '../components/BreadcrumbNav.vue'
import EmptyState from '../components/EmptyState.vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

const { t, locale } = useI18n()

// 全部业务逻辑由 useProductDetail 提供（与 vault 模板共用，保证功能一致）
const {
  getLocalizedText, siteCurrency, formatPrice,
  getPurchaseTypeLabel, getFulfillmentTypeLabel, getStockBadgeVariant, getStockStatusLabel,
  hasPromotionPrice, getPromotionPriceAmount, getPromotionSaveAmount,
  hasSkuPromotionPrice, getSkuPromotionSaveAmount,
  hasPromotionRules, getPromotionRules,
  formatPromotionRule, formatWholesaleTier, formatRelatedPostDate, normalizeSkuId,
  loading, product, readingContent, relatedPosts, currentImage, selectedSkuId, quantity, purchaseWarning,
  activeSkus, selectedSku,
  selectedSkuMemberPrice, hasMemberPrice,
  hasSelectedSkuWholesalePrice, selectedSkuWholesaleFinalIsMember, selectedSkuWholesaleFinalPrice,
  selectedSkuWholesaleRules,
  selectedSkuPromotionPrice, selectedSkuPromotionFinalIsMember, selectedSkuPromotionFinalPrice,
  showSelectedSkuMemberBadge,
  isSkuPurchasable, skuDisplayText, skuStockText, skuStockBadgeClass,
  quantityEffectiveLimit, quantityEffectiveMin, handleQuantityInput,
  requiresLogin, requiresSKUSelection, canPurchase, cannotPurchaseReason, contactFirst,
  categoryName, images,
  addToCart, buyNow, goLogin, loadProduct,
  mobileBarShowMemberPrice, mobileBarMemberPriceDisplay,
  mobileBarShowSkuPromotionPrice, mobileBarSkuPromotionPriceDisplay,
  mobileBarShowSkuPrice, mobileBarSkuPriceDisplay,
  mobileBarShowProductPromotionPrice, mobileBarProductPromotionPriceDisplay, mobileBarProductPriceDisplay,
} = useProductDetail()

const desktop = useMediaQuery('(min-width: 1024px)')
const geminiOptions = computed(() => {
  if (contactFirst.value || images.value.length !== 1) return null
  const rows = geminiAccountOptions(product.value, activeSkus.value, locale.value, siteCurrency.value)
  return desktop.value && rows ? rows.sort((a, b) => a.order - b.order) : rows
})
const geminiUnit = computed(() => geminiOptions.value?.find(opt => opt.id === selectedSkuId.value)?.amount)
const geminiTotal = computed(() => geminiAccountTotal(geminiUnit.value, quantity.value))
const geminiCategory = computed(() => '/categories/' + encodeURIComponent(product.value?.category?.slug || 'gemini'))

const pricedSku = computed(() => selectedSku.value ?? product.value)
const offer = computed(() => pricedSku.value?.timed_offer)
const offerPrice = computed(() => pricedSku.value?.effective_price_amount)

</script>

<style scoped>
.product-overview { margin-bottom: 28px; }
.product-overview-layout { display: grid; grid-template-columns: minmax(0, 1fr); gap: 20px; align-items: stretch; }
.product-media-panel { display: contents; }
.product-media-panel :deep(.product-image-gallery) { min-width: 0; padding: 12px; border: 1px solid var(--ui-border); border-radius: 16px; background: var(--ui-bg-elevated); }
.product-media-copy { order: 2; min-width: 0; display: grid; gap: 20px; padding: 20px; border: 1px solid var(--ui-border); border-radius: 16px; background: var(--ui-bg-elevated); }
.product-description h2 { margin-bottom: 10px; font-size: 15px; line-height: 1.5; font-weight: 700; }
.product-description p { font-size: 15px; line-height: 1.8; color: var(--ui-text-muted); overflow-wrap: anywhere; }
.product-delivery-note { margin-bottom: 20px; padding: 14px 0; border-bottom: 1px solid var(--ui-border); }
.product-conditions-desktop { display: none; }
.product-purchase-panel { order: 1; min-width: 0; padding: 20px; border: 1px solid var(--ui-border); border-radius: 16px; background: var(--ui-bg-elevated); }
.product-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; margin-bottom: 18px; }
.product-meta > div { margin: 0; }
.product-purchase-summary > .mb-4 { margin-bottom: 12px; }
.product-purchase-summary > .mb-6 { margin-bottom: 20px; }
.product-title { margin-bottom: 16px; font-size: 25px; font-weight: 750; line-height: 1.3; letter-spacing: -.025em; overflow-wrap: anywhere; }
.product-price-options { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, .85fr); gap: 16px; align-items: start; padding-bottom: 20px; margin-bottom: 4px; border-bottom: 1px solid var(--ui-border); }
.product-price, .product-skus { min-width: 0; }
.product-price :deep(.theme-price-lg) { font-size: clamp(23px, 5vw, 32px); line-height: 1.3; }
.product-skus > div { grid-template-columns: minmax(0, 1fr); }
.product-skus button { width: 100%; overflow-wrap: anywhere; }
.product-price :deep(.theme-price-lg) { font-size: clamp(23px, 5vw, 32px); overflow-wrap: anywhere; }
.product-skus { margin-bottom: 0; }
.product-conditions { margin-bottom: 16px; padding: 14px; border: 0; border-radius: 10px; }
.product-conditions :deep(ul) { margin-top: 8px; }
.product-conditions :deep(li + li) { margin-top: 6px; }
.product-quantity { margin-bottom: 16px; }
.product-quantity h2, .product-skus h2 { margin-bottom: 10px; letter-spacing: .02em; }
.product-full-details { margin-bottom: 36px; padding: 24px 0; border-top: 1px solid var(--ui-border); }
.product-full-details > h2 { margin-bottom: 20px; padding-bottom: 16px; font-size: 21px; }
.product-full-details :deep(.theme-prose) { font-size: 16px; line-height: 1.8; overflow-wrap: anywhere; }
.product-full-details :deep(.theme-prose h3) { margin-top: 1.5em; font-size: 19px; }
.product-detail-page :deep(.commerce-steps) { margin-bottom: 24px; }
@media (min-width: 1024px) {
  .product-detail-page { padding-top: 106px; }
  .product-detail-page :deep(nav[aria-label]) { margin-bottom: 20px; }
  .product-detail-page :deep(.commerce-steps) { padding-top: 12px; padding-bottom: 12px; margin-bottom: 20px; }
  .product-overview-layout { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 20px; }
  .product-media-panel { display: flex; min-width: 0; flex-direction: column; gap: 20px; padding: 20px; border: 1px solid var(--ui-border); border-radius: 16px; background: var(--ui-bg-elevated); }
  .product-media-panel :deep(.product-image-gallery) { padding: 0; border: 0; border-radius: 0; }
  .product-media-copy { order: initial; padding: 0 0 8px; border: 0; border-radius: 0; }
  .product-purchase-panel { order: initial; padding: 24px; display: flex; flex-direction: column; }
  .product-quantity { margin-top: auto; padding-top: 12px; }
  .product-conditions-desktop { display: block; margin-bottom: 0; }
  .product-conditions-mobile { display: none; }
  .product-title { font-size: 30px; }
  .product-price :deep(.theme-price-lg) { font-size: 32px; }
}
@media (min-width: 1440px) {
  .product-overview-layout { gap: 24px; }
  .product-title { font-size: 32px; }
}
@media (max-width: 359px) {
  .product-price-options { grid-template-columns: minmax(0, 1fr); gap: 20px; }
}
</style>
