import { shallowRef } from 'vue'

// The active article provides the place where its mobile support controls belong.
export const articleSupportDock = shallowRef<HTMLElement | null>(null)

export function setArticleSupportDock(element: unknown) {
  articleSupportDock.value = element instanceof HTMLElement ? element : null
}
