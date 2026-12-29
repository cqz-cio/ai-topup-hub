import { defineStore } from 'pinia'

// Storage separation only. The API resolves prices from the authenticated user.
export const usePricingScope = defineStore('pricing-scope', {
  state: () => ({ xPricingOwner: 0 }),
})
