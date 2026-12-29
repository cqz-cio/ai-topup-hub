import { shallowRef } from 'vue'
import { t } from '../api/client'
import type { WalletConfirmation } from '../utils/walletConfirmation'

export const walletRequest = shallowRef<WalletConfirmation>()
let settle: ((accepted: boolean) => void) | undefined

export function finishWalletConfirmation(accepted: boolean) {
  const done = settle
  settle = undefined
  walletRequest.value = undefined
  done?.(accepted)
}

export function confirmWalletPayment(request: WalletConfirmation): Promise<void> {
  finishWalletConfirmation(false)
  walletRequest.value = request
  return new Promise((resolve, reject) => {
    settle = accepted => accepted ? resolve() : reject(new Error(t('walletConfirmation.cancelled')))
  })
}
