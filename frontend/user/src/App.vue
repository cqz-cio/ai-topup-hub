<template>
  <!-- The root's stable scrollbar gutter already reserves space during body scroll locks. -->
  <ConfigProvider :scroll-body="{ padding: 0, margin: 0 }">
    <div id="app" class="min-h-screen bg-background text-foreground flex flex-col"
      :class="{ 'has-support-pet': supportEnabled, 'brand-scene': hasBrandScene, 'brand-product-scene': hasProductScene, 'brand-route-scene': !!pageScene }"
      :data-brand-page-scene="pageScene || undefined">
      <OceanSceneMotion v-if="hasBrandScene && (hasProductScene || pageScene)" :scene="hasProductScene ? 'detail' : pageScene!" />
      <BrandSceneMotion v-if="hasBrandScene && !hasProductScene && !pageScene" />
      <ErrorBoundary v-if="isStandalone"><RouterView /></ErrorBoundary>
      <!-- vault 模板：自带顶栏/页脚的外壳包裹页面（控制台仍走下方分支） -->
      <VaultLayout v-else-if="isVault && !isResellerConsole">
        <ErrorBoundary>
          <RouterView v-slot="{ Component }">
            <Transition name="page-fade" mode="out-in">
              <component :is="Component" :key="detailKey" />
            </Transition>
          </RouterView>
        </ErrorBoundary>
      </VaultLayout>

      <!-- classic 模板 / 分销控制台（保持原有结构不变） -->
      <template v-else>
        <Navbar v-if="!isResellerConsole" />
        <main class="flex-1" :class="isResellerConsole ? '' : 'pb-14 xl:pb-0'">
          <ErrorBoundary>
            <RouterView v-slot="{ Component }">
              <Transition name="page-fade" mode="out-in">
                <component :is="Component" :key="detailKey" />
              </Transition>
            </RouterView>
          </ErrorBoundary>
        </main>
        <Footer v-if="!isResellerConsole" />
        <BackToTop v-if="!isResellerConsole" />
        <MobileBottomNav v-if="!isResellerConsole" :class="{ 'detail-bottom-nav': hasProductScene }" />
      </template>

      <Loading :loading="appStore.loading" />
      <Toast />
      <ConfirmDialog />
      <PaymentBalanceDialog />
      <WalletConfirmationDialog />
      <ProductContactDialog />
      <SupportWidget v-if="supportEnabled" />
      <StoreEntryNotices v-if="appStore.config && isStoreEntryRoute(route.name)" />
    </div>
  </ConfigProvider>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import './styles/productDetailScene.css'
import './styles/brandPageScenes.css'
import './styles/oceanReading.css'
import { getBrandPageScene } from './utils/brandPageScene'
import { ConfigProvider } from 'reka-ui'
import { useRoute } from 'vue-router'
import { isStoreEntryRoute } from './components/announcements/entryNotice'
import { useAppStore } from './stores/app'
import { getActiveTemplate } from './templates/registry'
import Navbar from './components/Navbar.vue'
import Footer from './components/Footer.vue'
import Loading from './components/Loading.vue'
import Toast from './components/Toast.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import PaymentBalanceDialog from './components/PaymentBalanceDialog.vue'
import WalletConfirmationDialog from './components/WalletConfirmationDialog.vue'
import ProductContactDialog from './components/product/ProductContactDialog.vue'
import ErrorBoundary from './components/ErrorBoundary.vue'
import BackToTop from './components/BackToTop.vue'
import MobileBottomNav from './components/MobileBottomNav.vue'
import { useSiteIdentity } from './composables/useSiteIdentity'

// vault 外壳按需加载，classic 用户不会拉取其 chunk/样式
const VaultLayout = defineAsyncComponent(() => import('./templates/vault/layout/VaultLayout.vue'))
const OceanSceneMotion = defineAsyncComponent(() => import('./components/OceanSceneMotion.vue'))
const BrandSceneMotion = defineAsyncComponent(() => import('./components/BrandSceneMotion.vue'))
const StoreEntryNotices = defineAsyncComponent(() => import('./components/announcements/StoreEntryNotices.vue'))
const SupportWidget = defineAsyncComponent(() => import('./components/support/SupportWidget.vue'))

// config 由 router.beforeEach 统一加载，无需在此重复调用
const appStore = useAppStore()
const route = useRoute()
useSiteIdentity()

// Recreate only record-specific pages. Payment return flags may change within one order.
const detailKey = computed(() => {
  if (['order-detail', 'guest-order-detail', 'recharge-order-detail', 'blog-detail'].includes(String(route.name))) return route.path
  if (route.name !== 'payment') return undefined
  return JSON.stringify(Object.entries(route.query).filter(([key]) =>
    /^(?:amp;)*(?:order_no|out_trade_no|guest|recharge_no|biz_type)$/i.test(key.trim())))
})
const isResellerConsole = computed(() => route.meta.resellerConsole === true)
const isStandalone = computed(() => route.meta.standalone === true)
const supportEnabled = computed(() => !!appStore.config && !isStandalone.value && !isResellerConsole.value && !appStore.isResellerTenant)
// getActiveTemplate 读取 appStore.config（响应式），config 加载后会重新计算
const isVault = computed(() => getActiveTemplate() === 'vault')
const hasBrandScene = computed(() => !isStandalone.value && !isVault.value && !isResellerConsole.value && !appStore.isResellerTenant)
const hasProductScene = computed(() => hasBrandScene.value && route.name === 'product-detail')
const pageScene = computed(() => hasBrandScene.value ? getBrandPageScene(route.name) : null)
</script>

<style>
.has-support-pet .back-to-top { right: 172px; }
@media (max-width: 480px) { .has-support-pet .back-to-top { right: 144px; } }
.page-fade-enter-active,
.page-fade-leave-active {
  transition: opacity 200ms ease;
}

.page-fade-enter-from,
.page-fade-leave-to {
  opacity: 0;
}
</style>
