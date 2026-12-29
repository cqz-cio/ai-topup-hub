<script setup lang="ts">
import './member.css'
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { adminAPI } from '@/api/admin'
import type { AdminProduct } from '@/api/types'
import { useAdminAuthStore } from '@/stores/auth'
import { getLocalizedText } from '@/utils/format'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import UserPricePanel from './UserPricePanel.vue'
import { effectiveX, type PriceRow } from './effectiveX'

const props = defineProps<{ userId: number; siteCurrency: string }>()
const auth = useAdminAuthStore()
const router = useRouter()
const kind = ref<'pending' | 'domestic' | 'x'>('pending')
const canOpen = computed(() => auth.hasPermission('GET:/admin/products') && auth.hasPermission('GET:/admin/x-prices'))
const busy = ref(false)
const message = ref('')
const rows = ref<PriceRow[]>([])
const search = ref('')
const shown = computed(() => rows.value.filter(row => row.search.includes(search.value.trim().toLowerCase())))
const priced = computed(() => rows.value.filter(row => row.effective !== null).length)

let epoch = 0
async function reload() {
  const current = ++epoch
  const id = props.userId
  const stale = () => current !== epoch || id !== props.userId
  busy.value = true
  kind.value = 'pending'
  message.value = ''
  rows.value = []
  try {
    if (!Number.isSafeInteger(id) || id < 1 || !auth.hasPermission('GET:/admin/users')) {
      message.value = '无法核对客户身份，请确认用户列表查看权限。'
      return
    }
    // Only the protected admin list exposes the immutable pricing flag. Do not use route hints.
    const list = (await adminAPI.getUsers({ user_id: id, page: 1, page_size: 1 })).data.data
    if (stale()) return
    if (!Array.isArray(list) || list.length !== 1 || list[0]?.id !== id || typeof list[0].is_x_customer !== 'boolean') {
      throw Error('身份不明确')
    }
    if (!list[0].is_x_customer) {
      kind.value = 'domestic'
      return
    }
    kind.value = 'x'
    if (!canOpen.value) {
      message.value = '需要商品列表和 X 客户价的查看权限才能读取外网价。'
      return
    }
    const products: AdminProduct[] = []
    let pages = 1
    for (let page = 1; page <= pages; page++) {
      const response = (await adminAPI.getProducts({ page, page_size: 100, is_active: true })).data
      if (stale()) return
      if (!Array.isArray(response.data)) throw Error('商品数据异常')
      const count = response.pagination?.total_page || 1
      if (!Number.isSafeInteger(count) || count < 1 || (page > 1 && count !== pages)) throw Error('分页变化')
      pages = count
      products.push(...response.data)
      if (page === pages && typeof response.pagination?.total === 'number' && response.pagination.total !== products.length) throw Error('目录变化')
    }
    if (products.length && products.every(p => !p.category)) throw Error('缺少商品分类')
    const prices = (await adminAPI.getXPrices()).data.data
    if (stale()) return
    if (!Array.isArray(prices)) throw Error('价格数据异常')
    rows.value = effectiveX(products, prices, p => getLocalizedText(p.title))
  } catch {
    if (!stale()) message.value = kind.value === 'x' ? '外网价读取失败，请重新读取。' : '未能核对客户身份，请重新读取。'
  } finally {
    if (!stale()) busy.value = false
  }
}

watch(() => props.userId, (_id, _previous, onCleanup) => {
  onCleanup(() => { epoch++ })
  search.value = ''
  void reload()
}, { immediate: true })
</script>

<template>
  <UserPricePanel v-if="kind === 'domestic'" :user-id="userId" :site-currency="siteCurrency" />
  <section v-else class="xmember rounded-xl border border-border bg-card p-4 sm:p-6" :aria-busy="busy">
    <div class="xm-head">
      <div>
        <div class="xm-title"><h2 class="text-lg font-semibold">商品单价与手续费</h2><span v-if="kind === 'x'" class="admin-x-customer-badge"><b>X</b> 客户</span></div>
        <p v-if="kind === 'x'" class="text-sm text-muted-foreground">此账号使用 X 客户价。调整外网价会影响所有 X 客户，已有订单金额不变。</p>
      </div>
      <div class="xm-actions">
        <Button type="button" size="sm" variant="outline" :disabled="busy" @click="reload">重新读取</Button>
        <Button v-if="kind === 'x' && canOpen" type="button" size="sm" @click="router.push({ name: 'products', query: { panel: 'x-prices' } })">管理 X 客户价 <span aria-hidden="true">→</span></Button>
      </div>
    </div>
    <div v-if="kind === 'x'" class="xm-fee rounded-lg border border-border bg-muted/30">
      <div>
        <div class="xm-title"><strong>支付宝手续费率</strong><b class="xm-zero">0%</b></div>
        <p class="text-xs text-muted-foreground">新发起的商品付款、余额抵扣后的余款和钱包充值均免手续费。</p>
      </div>
      <div class="text-xs text-muted-foreground">按 100 元试算，手续费 <strong class="text-foreground">0.00 元</strong></div>
    </div>
    <p v-if="busy" role="status" class="text-sm text-muted-foreground">{{ kind === 'x' ? '正在读取外网价…' : '正在核对客户身份…' }}</p>
    <p v-else-if="message" role="alert" class="text-sm text-destructive">{{ message }}</p>
    <template v-else-if="kind === 'x' && canOpen">
      <div class="xm-tools">
        <Input v-model="search" type="search" aria-label="搜索商品" placeholder="搜索商品名称、编号或规格" />
        <span class="text-xs text-muted-foreground">已定外网价 {{ priced }} / {{ rows.length }} 个规格</span>
      </div>
      <div class="xm-list rounded-lg border border-border">
        <table aria-label="X 客户商品单价">
          <thead class="text-xs text-muted-foreground"><tr><th>商品 / 规格</th><th>公开单价</th><th>生效外网价（CNY）</th></tr></thead>
          <tbody>
            <tr v-for="row in shown" :key="row.key">
              <td>{{ row.title }}<small class="text-muted-foreground">{{ row.note }}</small></td>
              <td class="text-muted-foreground">{{ row.retail }}</td>
              <td><strong v-if="row.effective">{{ row.effective }}</strong><span v-else class="text-muted-foreground">未定价</span>
                <small class="text-muted-foreground">{{ !row.effective ? '对 X 客户隐藏' : row.special ? '规格外网价' : '商品外网价' }}</small>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-if="!shown.length" class="text-sm text-muted-foreground">{{ rows.length ? '没有匹配的商品' : '暂无在售规格' }}</p>
      </div>
    </template>
  </section>
</template>
