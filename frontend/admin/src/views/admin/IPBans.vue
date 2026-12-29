<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Ban, Search, ShieldBan } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ipBans, type IPBanList, type IPRule } from '@/api/ipBans'
import { useAdminAuthStore } from '@/stores/auth'
import { confirmAction } from '@/utils/confirm'
import { formatDate } from '@/utils/format'
import { notifySuccess } from '@/utils/notify'

const auth = useAdminAuthStore()
const route = useRoute()
const { t } = useI18n()
const canAdd = computed(() => auth.hasPermission('POST:/admin/ip-bans'))
const canRelease = computed(() => auth.hasPermission('POST:/admin/ip-bans/:id/revoke'))
const address = ref('')
const reason = ref('')
const publicReason = ref('')
const hours = ref(24)
const replacing = ref<IPRule | null>(null)
const details = ref<IPRule | null>(null)
const detailOpen = ref(false)
const form = ref<HTMLFormElement>()
const saving = ref(false)
const loading = ref(true)
const failed = ref(false)
const query = ref('')
const filter = ref('')
const page = ref(1)
const list = ref<IPBanList>({ rows: [], total: 0, now: '', gateway: 'unverified' })
let requestNumber = 0
let timer: ReturnType<typeof setInterval>
let debounce: ReturnType<typeof setTimeout>
let pendingReads = 0

async function reload() {
  const current = ++requestNumber
  pendingReads++
  try {
    const data = await ipBans.list(page.value, query.value.trim(), filter.value)
    if (current !== requestNumber) return
    list.value = data
    failed.value = false
  } catch {
    if (current === requestNumber) failed.value = true
  } finally {
    pendingReads--
    if (current === requestNumber) loading.value = false
  }
}
watch([query, filter], () => {
  clearTimeout(debounce)
  page.value = 1
  debounce = setTimeout(reload, 180)
})
watch(() => route.query.address, value => {
  replacing.value = null
  publicReason.value = ''
  reason.value = ''
  address.value = typeof value === 'string' ? value : ''
}, { immediate: true })
onMounted(() => {
  reload()
  timer = setInterval(() => {
    if (!document.hidden && !saving.value && !failed.value && !pendingReads) reload()
  }, 4000)
})
onBeforeUnmount(() => { requestNumber++; clearInterval(timer); clearTimeout(debounce) })
function goPage(offset: number) { page.value += offset; reload() }
function actor(id: number) { return id ? t('ipBans.admin', { id }) : t('ipBans.legacy') }
function state(row: IPRule) {
  if (row.revoked_at) return 'revoked'
  if (row.expires_at && Date.parse(row.expires_at) <= Date.parse(list.value.now)) return 'expired'
  if (row.scope !== 'global') return row.scope
  return list.value.gateway === 'ready' ? 'effective' : list.value.gateway
}
function stateLabel(row: IPRule) {
  const value = state(row)
  if (row.scope === 'global' && list.value.gateway !== 'ready' && ['revoked', 'expired'].includes(value)) return t('ipBans.releasePending')
  return t('ipBans.' + value)
}
function isOpen(row: IPRule) { return !['revoked', 'expired'].includes(state(row)) }
function showDetails(row: IPRule) { details.value = row; detailOpen.value = true }
function promote(row: IPRule) {
  replacing.value = row; address.value = row.address; reason.value = ''; publicReason.value = ''; hours.value = 24
  form.value?.scrollIntoView({ block: 'center' }); document.getElementById('ban-reason')?.focus()
}
function clearForm() { replacing.value = null; address.value = ''; reason.value = ''; publicReason.value = ''; hours.value = 24 }
async function create() {
  if (saving.value || !canAdd.value || !address.value.trim() || !reason.value.trim()) return
  const target = address.value.trim()
  const notice = publicReason.value.trim()
  const privateReason = reason.value.trim()
  const duration = hours.value
  const replacingID = replacing.value?.id
  saving.value = true
  try {
    const description = t('ipBans.confirmBan', { address: target }) + ' ' + t('ipBans.visible', { reason: notice || t('ipBans.fallback') })
    if (!await confirmAction({ title: t('ipBans.ban'), description, confirmText: t('ipBans.ban'), variant: 'destructive' })) return
    await ipBans.create(target, privateReason, duration, replacingID, notice)
    clearForm(); page.value = 1
    notifySuccess(t('ipBans.saved'))
    await reload()
  } catch { /* The API client reports request errors. */ }
  finally { saving.value = false }
}
async function revoke(row: IPRule) {
  if (saving.value || !canRelease.value) return
  saving.value = true
  try {
    if (!await confirmAction({ title: t('ipBans.release'), description: t('ipBans.confirmRevoke', { address: row.address }) })) return
    await ipBans.revoke(row.id)
    notifySuccess(t('ipBans.removed'))
    await reload()
  } catch { /* The API client reports request errors. */ }
  finally { saving.value = false }
}
</script>

<template>
  <div class="space-y-6">
    <div><h1 class="text-2xl font-semibold">{{ t('ipBans.title') }}</h1><p class="mt-1 text-sm text-muted-foreground">{{ t('ipBans.subtitle') }}</p></div>
    <section v-if="canAdd" class="rounded-xl border bg-card shadow-sm">
      <header class="flex items-center gap-3 rounded-t-xl border-b bg-muted/30 px-5 py-4">
        <span class="rounded-lg border bg-background p-2"><ShieldBan class="size-4" /></span>
        <h2 class="text-base font-semibold">{{ t(replacing ? 'ipBans.promote' : 'ipBans.add') }}</h2>
      </header>
      <form ref="form" class="space-y-4 p-5" @submit.prevent="create">
        <p v-if="replacing" class="text-sm text-muted-foreground">{{ t('ipBans.migration') }}</p>
        <div class="grid gap-4 md:grid-cols-[minmax(0,1.03fr)_minmax(7rem,.55fr)_minmax(0,1.45fr)]">
          <label class="space-y-1.5 text-sm font-medium" for="ban-address"><span>{{ t('ipBans.address') }}</span>
            <Input id="ban-address" v-model="address" :readonly="!!replacing" :disabled="saving" required maxlength="64" class="font-mono" :placeholder="t('ipBans.placeholder')" />
          </label>
          <label class="space-y-1.5 text-sm font-medium" for="ban-duration"><span>{{ t('ipBans.duration') }}</span>
            <select id="ban-duration" v-model.number="hours" :disabled="saving" class="block h-9 w-full rounded-md border border-input bg-background px-2">
              <option :value="1">{{ t('ipBans.hour') }}</option><option :value="24">{{ t('ipBans.day') }}</option><option :value="168">{{ t('ipBans.week') }}</option><option :value="0">{{ t('ipBans.forever') }}</option>
            </select>
          </label>
          <label class="space-y-1.5 text-sm font-medium" for="ban-reason"><span>{{ t('ipBans.privateReason') }}</span>
            <Input id="ban-reason" v-model="reason" :disabled="saving" maxlength="300" required :placeholder="t('ipBans.reasonHint')" />
          </label>
        </div>
        <div class="space-y-1.5">
          <label class="text-sm font-medium" for="ban-public-reason">{{ t('ipBans.publicReason') }}</label>
          <Input id="ban-public-reason" v-model="publicReason" :disabled="saving" maxlength="100" aria-describedby="ban-public-hint" :placeholder="t('ipBans.fallback')" />
          <p id="ban-public-hint" class="text-xs text-muted-foreground">{{ t('ipBans.publicHint') }}</p>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
          <p class="text-xs text-muted-foreground">{{ t('ipBans.warning') }}</p>
          <div class="flex gap-2"><Button v-if="replacing" type="button" variant="outline" size="sm" :disabled="saving" @click="clearForm">{{ t('ipBans.cancel') }}</Button>
            <Button type="submit" size="sm" :disabled="saving || !address.trim() || !reason.trim()"><Ban class="size-4" />{{ t('ipBans.ban') }}</Button></div>
        </div>
      </form>
    </section>
    <section class="overflow-hidden rounded-xl border bg-card shadow-sm">
      <header class="flex flex-wrap items-center justify-between gap-3 px-5 py-4">
        <h2 class="text-base font-semibold">{{ t('ipBans.records') }}</h2>
        <div class="flex flex-wrap gap-2"><div class="relative"><Search class="absolute top-2.5 left-2.5 size-3.5 text-muted-foreground" />
          <Input v-model="query" class="h-8 w-40 pl-8 text-xs" :aria-label="t('ipBans.search')" :placeholder="t('ipBans.search')" /></div>
          <select v-model="filter" :aria-label="t('ipBans.status')" class="h-8 rounded-md border bg-background px-2 text-xs"><option value="">{{ t('ipBans.all') }}</option>
            <option v-for="key in ['active','order','inactive','revoked','expired']" :key="key" :value="key">{{ t('ipBans.' + key) }}</option></select>
        </div>
      </header>
      <div v-if="failed" role="alert" class="flex items-center gap-2 border-t px-5 py-3 text-sm">{{ t('ipBans.error') }} <Button size="sm" variant="outline" @click="reload">{{ t('ipBans.retry') }}</Button></div>
      <p v-else-if="!loading && list.gateway !== 'ready'" role="status" class="border-t px-5 py-2 text-xs text-amber-800 dark:text-amber-300">{{ t(list.gateway === 'pending' ? 'ipBans.pendingNote' : 'ipBans.unverifiedNote') }}</p>
      <div class="overflow-x-auto"><table class="w-full min-w-[700px] text-left text-sm">
        <thead class="border-y bg-muted/40 text-xs text-muted-foreground"><tr>
          <th v-for="key in ['address','reasonActor','until','status','actions']" :key="key" class="px-5 py-3 font-medium last:text-right">{{ t('ipBans.' + key) }}</th>
        </tr></thead>
        <tbody><tr v-for="row in list.rows" :key="row.id" class="border-b">
          <td class="px-5 py-3 font-mono text-xs"><button type="button" class="text-left hover:underline" @click="showDetails(row)">{{ row.address }}</button></td>
          <td class="max-w-60 break-words px-5 py-3">{{ row.reason }}<small class="block text-xs text-muted-foreground">{{ actor(row.created_by) }} · {{ formatDate(row.created_at) }}</small></td>
          <td class="whitespace-nowrap px-5 py-3 text-xs">{{ row.expires_at ? formatDate(row.expires_at) : t('ipBans.forever') }}</td>
          <td class="px-5 py-3"><span class="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-xs" :class="{
            'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300': state(row) === 'effective',
            'border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-300': ['pending','unverified','order'].includes(state(row))
          }"><i class="size-1.5 rounded-full bg-current" />{{ stateLabel(row) }}</span></td>
          <td class="px-5 py-3 text-right"><div class="flex flex-wrap justify-end gap-2">
            <Button v-if="isOpen(row) && row.scope !== 'global' && canAdd" size="sm" variant="outline" :disabled="saving" @click="promote(row)">{{ t('ipBans.promote') }}</Button>
            <Button v-if="isOpen(row) && canRelease" size="sm" variant="outline" :disabled="saving" @click="revoke(row)">{{ t('ipBans.release') }}</Button>
            <Button v-else size="sm" variant="outline" @click="showDetails(row)">{{ t('ipBans.detail') }}</Button></div></td>
        </tr><tr v-if="!loading && !failed && !list.rows.length"><td colspan="5" class="p-7 text-center text-muted-foreground">{{ t('ipBans.empty') }}</td></tr></tbody>
      </table></div>
      <footer class="flex items-center justify-between px-5 py-3 text-xs text-muted-foreground">{{ t('ipBans.total', { count: list.total }) }}
        <div v-if="page > 1 || list.total > 20" class="flex gap-2"><Button size="sm" variant="outline" :disabled="page <= 1" @click="goPage(-1)">{{ t('ipBans.prev') }}</Button><Button size="sm" variant="outline" :disabled="page * 20 >= list.total" @click="goPage(1)">{{ t('ipBans.next') }}</Button></div>
      </footer>
    </section>
    <Dialog v-model:open="detailOpen"><DialogContent><DialogHeader><DialogTitle>{{ t('ipBans.detail') }}</DialogTitle></DialogHeader>
      <dl v-if="details" class="grid grid-cols-[auto_1fr] gap-x-5 gap-y-2 text-sm">
        <dt>{{ t('ipBans.address') }}</dt><dd class="break-all font-mono">{{ details.address }}</dd>
        <dt>{{ t('ipBans.scope') }}</dt><dd>{{ t('ipBans.' + details.scope) }}</dd>
        <dt>{{ t('ipBans.privateReason') }}</dt><dd class="break-words">{{ details.reason }}</dd>
        <template v-if="details.scope === 'global'"><dt>{{ t('ipBans.publicReason') }}</dt><dd class="break-words">{{ details.public_reason || t('ipBans.fallback') }}</dd></template>
        <dt>{{ t('ipBans.created') }}</dt><dd>{{ formatDate(details.created_at) }} · {{ actor(details.created_by) }}</dd>
        <template v-if="details.revoked_at"><dt>{{ t('ipBans.released') }}</dt><dd>{{ formatDate(details.revoked_at) }} · {{ actor(details.revoked_by) }}</dd></template>
      </dl>
    </DialogContent></Dialog>
  </div>
</template>
