<script setup lang="ts">
import { ref, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { Button } from '@/components/ui/button'
import { paymentAPI } from '../api'
import { useUserAuthStore } from '../stores/userAuth'
import { walletRequest, finishWalletConfirmation } from '../composables/useWalletConfirmation'

const { t } = useI18n()
const route = useRoute()
const auth = useUserAuthStore()
const challenge = ref<{id: number; method: string}>()
const code = ref('')
const error = ref('')
const busy = ref(false)
const cancel = () => finishWalletConfirmation(false)

watch(walletRequest, () => {
  challenge.value = undefined
  code.value = ''
  error.value = ''
  busy.value = false
}, { flush: 'sync' })
watch(() => [route.fullPath, auth.token], cancel)
onBeforeUnmount(cancel)

async function submit() {
  const request = walletRequest.value
  if (!request || busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (!challenge.value) {
      const response = await paymentAPI.startConfirmation(request.ticket)
      if (walletRequest.value === request) challenge.value = response.data.data
    } else {
      await paymentAPI.verifyConfirmation(request.ticket, challenge.value.id, code.value)
      if (walletRequest.value === request) finishWalletConfirmation(true)
    }
  } catch (err: any) {
    if (walletRequest.value === request) error.value = err.message || t('common.api.requestFailed')
  } finally {
    if (walletRequest.value === request) busy.value = false
  }
}
</script>

<template>
  <DialogRoot :open="!!walletRequest" @update:open="value => { if (!value) cancel() }">
    <DialogPortal>
      <DialogOverlay class="fixed inset-0 z-[150] bg-black/40 backdrop-blur-sm" />
      <DialogContent v-if="walletRequest" class="fixed left-1/2 top-1/2 z-[150] w-[calc(100%-2rem)] max-w-[440px] -translate-x-1/2 -translate-y-1/2 rounded-2xl border bg-card p-6 text-card-foreground shadow-2xl">
        <DialogTitle class="text-xl font-bold">{{ t('walletConfirmation.title') }}</DialogTitle>
        <DialogDescription class="my-3 break-words">{{ t('walletConfirmation.description', { order: walletRequest.order_no, amount: walletRequest.amount, currency: walletRequest.currency }) }}</DialogDescription>
        <form class="space-y-3" @submit.prevent="submit">
          <template v-if="challenge">
            <p>{{ t(challenge.method === 'totp' ? 'walletConfirmation.totp' : 'walletConfirmation.email') }}</p>
            <label class="block">{{ t('walletConfirmation.code') }}
              <input v-model="code" class="mt-1 block w-full rounded-md border bg-background px-3 py-2" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required />
            </label>
          </template>
          <p v-if="error" role="alert" class="text-sm text-destructive">{{ error }}</p>
          <div class="flex justify-end gap-2">
            <Button type="button" variant="outline" @click="cancel">{{ t('walletConfirmation.cancel') }}</Button>
            <Button type="submit" :disabled="busy || (!!challenge && code.length !== 6)">{{ t(challenge ? 'walletConfirmation.pay' : 'walletConfirmation.start') }}</Button>
          </div>
        </form>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>
