import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { useRouter } from 'vue-router'
import { userAuthAPI } from '../api'
import { discardLegacyBearer, forgetSession, readSession, saveSession, sessionStorageKey } from '../utils/browserSession'

export const useUserAuthStore = defineStore('user-auth', () => {
    const router = useRouter()

    discardLegacyBearer()
    const token = ref(readSession())
    let parsedUser = null
    try {
        const storedUser = token.value ? localStorage.getItem('user_profile') : null
        if (storedUser && storedUser !== 'undefined') {
            parsedUser = JSON.parse(storedUser)
        }
    } catch (e) {
        console.error('Failed to parse user profile from localStorage', e)
        try { localStorage.removeItem('user_profile') } catch { /* Storage is unavailable. */ }
    }
    const user = ref<any>(parsedUser)
    const loading = ref(false)

    // 2FA 挑战中间状态（不持久化到 localStorage）
    const challengeToken = ref<string>('')
    const challengeExpiresAt = ref<string>('')

    const isAuthenticated = computed(() => !!token.value)

    const setSession = (csrf: string) => {
        saveSession(csrf)
        token.value = csrf
    }

    const setUser = (newUser: any) => {
        user.value = newUser
        try { localStorage.setItem('user_profile', JSON.stringify(newUser)) } catch { /* Use this tab's profile. */ }
    }

    const clearAuth = () => {
        token.value = ''
        user.value = null
        forgetSession()
    }

    const sendVerifyCode = async (payload: any) => {
        loading.value = true
        try {
            await userAuthAPI.sendVerifyCode(payload)
            return true
        } finally {
            loading.value = false
        }
    }

    const register = async (payload: any) => {
        loading.value = true
        try {
            const response = await userAuthAPI.register(payload)
            const { csrf_token: csrf, user: userData } = response.data.data
            setSession(csrf)
            if (userData) {
                setUser(userData)
            }
            return true
        } finally {
            loading.value = false
        }
    }

    const clearChallenge = () => {
        challengeToken.value = ''
        challengeExpiresAt.value = ''
    }

    const login = async (payload: any) => {
        loading.value = true
        try {
            const response = await userAuthAPI.login(payload)
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const verify2FA = async (payload: { code?: string; recovery_code?: string }) => {
        if (!challengeToken.value) {
            throw new Error('challenge_token_missing')
        }
        loading.value = true
        try {
            const response = await userAuthAPI.verify2FA({
                challenge_token: challengeToken.value,
                ...payload,
            })
            const data = response.data.data || {}
            const { csrf_token: csrf, user: userData } = data
            setSession(csrf)
            setUser(userData)
            clearChallenge()
            return true
        } finally {
            loading.value = false
        }
    }

    const handleLoginResponse = (data: any): { requiresTotp: boolean } => {
        if (data?.requires_totp) {
            challengeToken.value = data.challenge_token || ''
            challengeExpiresAt.value = data.challenge_expires_at || ''
            return { requiresTotp: true }
        }
        clearChallenge()
        const { csrf_token: csrf, user: userData } = data || {}
        setSession(csrf)
        setUser(userData)
        return { requiresTotp: false }
    }

    const telegramLogin = async (payload: any) => {
        loading.value = true
        try {
            const response = await userAuthAPI.telegramLogin(payload)
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const telegramOidcLogin = async (payload: { code: string; state: string }) => {
        loading.value = true
        try {
            const response = await userAuthAPI.telegramOidcCallback(payload)
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const telegramMiniAppLogin = async (initData: string) => {
        loading.value = true
        try {
            const response = await userAuthAPI.telegramMiniAppLogin({ init_data: initData })
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const googleLogin = async (credential: string) => {
        loading.value = true
        try {
            const response = await userAuthAPI.googleLogin({ credential })
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const googleRedirectLogin = async () => {
        loading.value = true
        try {
            const response = await userAuthAPI.googleRedirectExchange()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const forgotPassword = async (payload: any) => {
        loading.value = true
        try {
            await userAuthAPI.forgotPassword(payload)
            return true
        } finally {
            loading.value = false
        }
    }

    const syncUserProfile = (profile: {
        id?: number
        email?: string
        nickname?: string
        locale?: string
        email_verified_at?: string | null
        email_change_mode?: 'bind_only' | 'change_with_old_and_new'
        password_change_mode?: 'set_without_old' | 'change_with_old'
    }) => {
        const nextUser = { ...(user.value || {}), ...profile }
        setUser(nextUser)
    }

    const logout = async (redirect = '/auth/login', all = false) => {
        const previous = readSession()
        try {
            await userAuthAPI.logout(all)
        } catch (error: any) {
            if (error?.status !== 401) {
                window.alert(error?.message || '退出失败，请重试')
                return
            }
        }
        if (readSession() && readSession() !== previous) return
        clearAuth()
        await router.push(redirect)
    }

    window.addEventListener('storage', event => {
        if (event.key !== sessionStorageKey && event.key !== null) return
        if (token.value !== readSession()) window.location.reload()
    })

    return {
        token,
        user,
        loading,
        challengeToken,
        challengeExpiresAt,
        isAuthenticated,
        sendVerifyCode,
        register,
        login,
        verify2FA,
        clearChallenge,
        telegramLogin,
        telegramOidcLogin,
        telegramMiniAppLogin,
        googleLogin,
        googleRedirectLogin,
        forgotPassword,
        syncUserProfile,
        setSession,
        logout,
    }
})
