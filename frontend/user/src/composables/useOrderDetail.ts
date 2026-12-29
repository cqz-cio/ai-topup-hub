import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { userOrderAPI } from '../api'
import { useUserAuthStore } from '../stores/userAuth'
import { debounceAsync } from '../utils/debounce'
import { useConfirmDialog } from './useConfirmDialog'
import { toast } from './useToast'
import { useOrderDisplayHelpers } from './useOrderDisplayHelpers'
import { createOrderDetailPolling, needsOrderDetailRefresh } from '../utils/orderDetailPolling'
import { createCardPlatformBalanceNotice } from '../utils/orderDelivery'

/**
 * 已登录用户订单详情逻辑（classic + vault 共用）。
 */
export function useOrderDetail() {
  const route = useRoute()
  const router = useRouter()
  const { confirm: showConfirm } = useConfirmDialog()
  const { t } = useI18n()

  const loading = ref(true)
  const order = ref<any>(null)
  const fulfillmentDownloading = ref(false)
  let disposed = false
  let requestVersion = 0

  const helpers = useOrderDisplayHelpers(order)
  const notifyBalanceIssue = createCardPlatformBalanceNotice(() => {
    toast.error(t('shopUi.cardPlatformBalanceInsufficient'), { duration: 8000 })
  })

  const deliverySessionKey = ref(0)
  const authStore = useUserAuthStore()
  watch(() => authStore.token, () => { deliverySessionKey.value++ }, { flush: 'sync' })
  const loadDelivery = async (orderNo: string) => {
    const token = authStore.token
    const parentOrderNo = String(route.params.order_no || '')
    const response = await userOrderAPI.delivery(orderNo)
    if (disposed || token !== authStore.token || parentOrderNo !== String(route.params.order_no || '')
      || response.data.data?.order_no !== orderNo) throw new Error('Delivery access changed')
    return response.data.data
  }

  const handleDownloadFulfillment = async (orderNo: string) => {
    if (fulfillmentDownloading.value) return
    fulfillmentDownloading.value = true
    try {
      const token = authStore.token
      const parentOrderNo = String(route.params.order_no || '')
      const res = await userOrderAPI.downloadFulfillment(orderNo)
      if (disposed || token !== authStore.token || parentOrderNo !== String(route.params.order_no || '')) return
      const blob = new Blob([res.data], { type: 'text/plain; charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `fulfillment-${orderNo}.txt`
      a.click()
      URL.revokeObjectURL(url)
    } catch { toast.error(t('shopUi.downloadFailed')) } finally {
      fulfillmentDownloading.value = false
    }
  }

  const loadOrder = async (options?: { silent?: boolean }) => {
    const silent = options?.silent === true
    const version = ++requestVersion
    const orderNo = String(route.params.order_no || '').trim()
    const isCurrent = () => !disposed && version === requestVersion && orderNo === String(route.params.order_no || '').trim()
    if (!silent) loading.value = true
    try {
      const response = await userOrderAPI.detail(orderNo)
      if (!isCurrent()) return
      order.value = response.data.data
      notifyBalanceIssue(order.value)
    } catch (error) {
      if (isCurrent() && !silent) order.value = null
    } finally {
      if (isCurrent()) {
        if (!silent) loading.value = false
        polling.schedule()
      }
    }
  }

  const polling = createOrderDetailPolling(
    () => loadOrder({ silent: true }),
    () => !loading.value && needsOrderDetailRefresh(order.value),
  )

  const debouncedLoadOrder = debounceAsync(loadOrder, 300)

  const cancelOrder = async () => {
    const target = order.value?.order_no
    const token = authStore.token
    const valid = () => !disposed && token === authStore.token && route.name === 'order-detail'
      && order.value?.order_no === target && route.params.order_no === target
    if (!target || !valid()) return
    const confirmed = await showConfirm({
      title: t('orderDetail.cancel'),
      message: t('orderDetail.cancelConfirm'),
      confirmText: t('common.confirm'),
      cancelText: t('common.cancel'),
      variant: 'danger',
    })
    if (!confirmed || !valid()) return
    try {
      await userOrderAPI.cancel(target)
      if (valid()) await debouncedLoadOrder()
    } catch {
      toast.error(t('orderDetail.cancelFailed'))
    }
  }

  onMounted(() => {
    if (!route.params.order_no) {
      router.push('/me/orders')
      return
    }
    loadOrder()
  })

  onUnmounted(() => {
    disposed = true
    polling.stop()
    debouncedLoadOrder.cancel()
  })

  return {
    loading,
    order,
    debouncedLoadOrder,
    cancelOrder,
    fulfillmentDownloading,
    handleDownloadFulfillment,
    loadDelivery,
    deliverySessionKey,
    ...helpers,
  }
}
