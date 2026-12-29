import { computed, onScopeDispose, ref } from 'vue'
import { adminAPI } from '@/api/admin'

interface Stats {
  total: number
  by_status: Record<string, number>
  oldest_manual_review_at?: string | null
}

export function useProcurementStats() {
  const data = ref<Stats | null>(null)
  const failed = ref(false)
  let request = 0
  function reset() {
    ++request
    data.value = null
    failed.value = false
  }
  async function load(params?: Record<string, unknown>) {
    reset()
    const current = request
    try {
      const response = await adminAPI.getProcurementOrderStats(params)
      const value = response.data?.data
      if (!value?.by_status || typeof value.total !== 'number') throw new Error('Invalid procurement statistics')
      if (request === current) data.value = value
    } catch {
      if (request === current) failed.value = true
    }
  }
  onScopeDispose(reset)
  const reviewCount = computed(() => data.value ? (data.value.by_status.manual_review ?? 0) : null)
  return { data, failed, reviewCount, load, reset }
}
