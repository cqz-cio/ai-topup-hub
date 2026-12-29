import { defineStore } from 'pinia'
import { ref, computed, watch } from 'vue'
import { usePricingScope } from './pricingScope.ts'
import type { CartItem } from './cart'
import { readBuyNowSession, saveBuyNowSession, clearBuyNowSession } from '../utils/buyNowSession.ts'

export const useBuyNowStore = defineStore('buyNow', () => {
    const auth = usePricingScope()
    const saved = readBuyNowSession()
    const item = ref<CartItem | null>((saved?.xPricingOwner || 0) === auth.xPricingOwner ? saved : null)

    const hasItem = computed(() => item.value !== null)

    const setItem = (newItem: CartItem) => {
        if (auth.xPricingOwner && (newItem.pricingUserId !== auth.xPricingOwner || !newItem.userPriceAmount)) return
        item.value = auth.xPricingOwner ? { ...newItem, xPricingOwner: auth.xPricingOwner } : { ...newItem }
        saveBuyNowSession(item.value)
    }

    const clear = () => {
        item.value = null
        clearBuyNowSession()
    }

    watch(() => auth.xPricingOwner, clear, { flush: 'sync' })
    return {
        item,
        hasItem,
        setItem,
        clear,
    }
})
