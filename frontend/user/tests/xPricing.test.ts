import test from 'node:test'
import assert from 'node:assert/strict'
import { createPinia } from 'pinia'
import { usePricingScope } from '../src/stores/pricingScope.ts'
import { useBuyNowStore } from '../src/stores/buyNow.ts'
import { useCartStore } from '../src/stores/cart.ts'
import { isPublicAuthEndpoint } from '../src/utils/authEndpoints.ts'

test('X entry uses public verification endpoints and never shares a domestic shopping bag', () => {
  assert.ok(isPublicAuthEndpoint('/auth/x/send-verify-code'))
  assert.ok(isPublicAuthEndpoint('/auth/x/register'))
  const values = new Map<string,string>()
  const storage = {
    getItem: (k: string) => values.get(k) ?? null,
    setItem: (k: string, v: string) => values.set(k,v),
    removeItem: (k: string) => values.delete(k),
  }
  const old = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const win = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis,'localStorage',{configurable:true,value:storage})
  Object.defineProperty(globalThis,'window',{configurable:true,value:{sessionStorage:storage}})
  try {
    const pinia = createPinia()
    const scope = usePricingScope(pinia)
    const cart = useCartStore(pinia)
    const buy = useBuyNowStore(pinia)
    const basic = { productId:1, skuId:5, slug:'plus', title:'Plus', priceAmount:'130.00', quantity:1 }
    cart.addItem(basic)
    buy.setItem(basic)
    scope.xPricingOwner = 7
    assert.equal(buy.item, null)
    cart.addItem(basic)
    assert.equal(cart.totalItems, 0)
    const external = { ...basic, pricingUserId:7, priceAmount:'149.00', userPriceAmount:'149.00' }
    cart.addItem(external)
    buy.setItem(external)
    assert.equal(cart.totalItems, 1)
    assert.equal(useBuyNowStore(createPinia()).item, null)
    scope.xPricingOwner = 9
    assert.equal(cart.totalItems, 0)
    assert.equal(buy.item, null)
    scope.xPricingOwner = 0
    assert.equal(cart.items[0]?.priceAmount,'130.00')
    scope.xPricingOwner = 7
    assert.equal(cart.items[0]?.priceAmount,'149.00')
  } finally {
    if (old) Object.defineProperty(globalThis,'localStorage',old)
    else Reflect.deleteProperty(globalThis,'localStorage')
    if (win) Object.defineProperty(globalThis,'window',win)
    else Reflect.deleteProperty(globalThis,'window')
  }
})
