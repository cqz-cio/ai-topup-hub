// A mounted support widget cancels this event to acknowledge the handoff.
export const shopSupportContactsEvent = 'shop:open-support-contacts'

export function openShopSupportContacts(): boolean {
  return !window.dispatchEvent(new Event(shopSupportContactsEvent, { cancelable: true }))
}
