export interface WalletConfirmation {
  order_no: string
  amount: string
  currency: string
  ticket: string
}

export function readWalletConfirmation(data: any): WalletConfirmation | undefined {
  const value = data?.wallet_confirmation
  if (value && [value.order_no, value.amount, value.currency, value.ticket].every(item => typeof item === 'string' && item.length)) return value
}

type PaymentResponse = { data: { data: any } }

// Combined checkout already created the order when it requested verification.
export async function payWithConfirmation(
  first: () => Promise<PaymentResponse>,
  confirm: (request: WalletConfirmation) => Promise<void>,
  retry: (orderNo: string) => Promise<PaymentResponse>,
  remember?: (orderNo: string) => void,
): Promise<PaymentResponse> {
  let request: WalletConfirmation | undefined
  try {
    const response = await first()
    request = readWalletConfirmation(response.data.data)
    if (!request) return response
  } catch (error: any) {
    request = readWalletConfirmation(error?.data)
    if (!request) throw error
  }
  remember?.(request.order_no)
  await confirm(request)
  const response = await retry(request.order_no)
  return { data: { ...response.data, data: { ...response.data.data, order_no: request.order_no } } }
}
