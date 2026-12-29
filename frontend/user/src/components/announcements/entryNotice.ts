// This switch controls only the storefront message, independently of payment channels.
export const wechatPaymentNotice = { enabled: false, version: 'wechat-pay-20261210' }

type EntryPanel = 'payment' | 'guide' | null
export type NoticeReceipt = { payment: string; guide: string }
const receiptKey = 'pi_storefront_payment_notice'

export function isStoreEntryRoute(name: unknown): boolean {
  return name === 'home' || name === 'products' || name === 'category-products' || name === 'product-detail'
}

export function selectEntryPanel(input: {
  route: unknown; listMode: boolean; paymentVersion: string; receipt: NoticeReceipt | null
  guideVersion: string; autoShowGuide: boolean
}): EntryPanel {
  const { route, listMode, paymentVersion, receipt, guideVersion, autoShowGuide } = input
  if (!isStoreEntryRoute(route)) return null
  if (paymentVersion && receipt?.payment !== paymentVersion) return 'payment'
  const guideRoute = route === 'home' || (listMode && (route === 'products' || route === 'category-products'))
  if (!guideRoute || !guideVersion || !autoShowGuide) return null
  // A guide already offered in this visit must not immediately pop up on a refresh.
  if (paymentVersion && receipt?.payment === paymentVersion && receipt.guide === guideVersion) return null
  return 'guide'
}

export function createNoticeSession(storage: () => Pick<Storage, 'getItem' | 'setItem'> = () => window.sessionStorage) {
  let memory: NoticeReceipt | null = null
  return {
    read(): NoticeReceipt | null {
      if (memory) return memory
      try {
        const item = JSON.parse(storage().getItem(receiptKey) || 'null')
        if (typeof item?.payment === 'string' && typeof item?.guide === 'string') return item
      } catch { /* Disabled storage or an obsolete record is equivalent to a new visit. */ }
      return null
    },
    dismiss(payment: string, guide: string) {
      memory = { payment, guide }
      try { storage().setItem(receiptKey, JSON.stringify(memory)) } catch { /* Still remembered during SPA navigation. */ }
    },
  }
}

export const entryNoticeSession = createNoticeSession()
