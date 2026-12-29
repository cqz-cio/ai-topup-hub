import { userApi } from './client'
import type { CreatePaymentPayload } from './types'

type GuestAuthInput = {
    email?: string
    order_password?: string
    [key: string]: any
}

function encodeGuestAuthorization(email: string, orderPassword: string): string {
    const bytes = new TextEncoder().encode(`${email.trim().toLowerCase()}\n${orderPassword.trim()}`)
    let binary = ''
    for (const byte of bytes) {
        binary += String.fromCharCode(byte)
    }
    const token = btoa(binary)
        .replace(/\+/g, '-')
        .replace(/\//g, '_')
        .replace(/=+$/g, '')
    return `Guest ${token}`
}

function splitGuestAuth(input: GuestAuthInput = {}) {
    const { email = '', order_password = '', ...payload } = input
    return {
        payload,
        headers: {
            Authorization: encodeGuestAuthorization(String(email), String(order_password)),
        },
    }
}

function withGuestAuth(input: GuestAuthInput, options: Record<string, any> = {}) {
    const { payload, headers } = splitGuestAuth(input)
    return {
        payload,
        options: {
            ...options,
            headers: { ...(options.headers || {}), ...headers },
        },
    }
}

export const userOrderAPI = {
    preview: (data: any) => userApi.post('/orders/preview', data),
    getPaymentChannels: (data: any) => userApi.post('/order/payment-channels', data),
    create: (data: any) => userApi.post('/orders', data),
    createAndPay: (data: any) => userApi.post('/orders/create-and-pay', data),
    list: (params?: any) => userApi.get('/orders', { params }),
    stats: (params?: any) => userApi.get('/orders/stats', { params }),
    detail: (orderNo: string, options?: any) => userApi.get(`/orders/${encodeURIComponent(orderNo)}`, options),
    cancel: (orderNo: string) => userApi.post(`/orders/${encodeURIComponent(orderNo)}/cancel`),
    delivery: (orderNo: string) => userApi.get(`/orders/${encodeURIComponent(orderNo)}/fulfillment`, { silentBusinessError: true, cache: 'no-store' }),
    downloadFulfillment: (orderNo: string) => userApi.get(`/orders/${encodeURIComponent(orderNo)}/fulfillment/download`, { blob: true, cache: 'no-store' }),
}

export const guestOrderAPI = {
    preview: (data: any) => userApi.post('/guest/orders/preview', data),
    create: (data: any) => userApi.post('/guest/orders', data),
    createAndPay: (data: any) => userApi.post('/guest/orders/create-and-pay', data),
    list: (params: GuestAuthInput) => {
        const request = withGuestAuth(params)
        return userApi.get('/guest/orders', { ...request.options, params: request.payload })
    },
    detail: (orderNo: string, params: GuestAuthInput, options?: any) => {
        const request = withGuestAuth(params, options)
        return userApi.get(`/guest/orders/${encodeURIComponent(orderNo)}`, { ...request.options, params: request.payload })
    },
    delivery: (orderNo: string, params: GuestAuthInput) => {
        const request = withGuestAuth(params, { silentBusinessError: true, cache: 'no-store' })
        return userApi.get(`/guest/orders/${encodeURIComponent(orderNo)}/fulfillment`, request.options)
    },
    downloadFulfillment: (orderNo: string, params: GuestAuthInput) => {
        const request = withGuestAuth(params, { blob: true, cache: 'no-store' })
        return userApi.get(`/guest/orders/${encodeURIComponent(orderNo)}/fulfillment/download`, { ...request.options, params: request.payload })
    },
    createPayment: (data: GuestAuthInput) => {
        const request = withGuestAuth(data)
        return userApi.post('/guest/payments', request.payload, request.options)
    },
    capturePayment: (id: number, data: GuestAuthInput) => {
        const request = withGuestAuth(data)
        return userApi.post(`/guest/payments/${id}/capture`, request.payload, request.options)
    },
    balanceNotice: (params: GuestAuthInput) => {
        const request = withGuestAuth(params, { silentBusinessError: true })
        return userApi.get('/guest/payments/balance-notice', { ...request.options, params: request.payload })
    },
    latestPayment: (params: GuestAuthInput) => {
        const request = withGuestAuth(params, { silentBusinessError: true })
        return userApi.get('/guest/payments/latest', { ...request.options, params: request.payload })
    },
}

export const paymentAPI = {
    startConfirmation: (ticket: string) => userApi.post('/wallet/spend-confirmation/start', { ticket }, { silentBusinessError: true }),
    verifyConfirmation: (ticket: string, id: number, code: string) => userApi.post('/wallet/spend-confirmation/verify', { ticket, id, code }, { silentBusinessError: true }),
    balanceNotice: (params: any) => userApi.get('/payments/balance-notice', { params, silentBusinessError: true }),
    create: (data: CreatePaymentPayload) => userApi.post('/payments', data),
    capture: (id: number) => userApi.post(`/payments/${id}/capture`),
    latest: (params: any) => userApi.get('/payments/latest', { params, silentBusinessError: true }),
}
