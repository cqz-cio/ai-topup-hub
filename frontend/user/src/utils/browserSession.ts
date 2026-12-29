// JavaScript only retains the CSRF value. The browser owns the session cookie.
export const sessionStorageKey = 'user_session_csrf'
let memory = ''

export function readSession(): string {
    try { return localStorage.getItem(sessionStorageKey) || '' } catch { return memory }
}

export function saveSession(csrf: string) {
    if (!csrf) throw new Error('请刷新商城后重新登录')
    memory = csrf
    try { localStorage.setItem(sessionStorageKey, csrf) } catch { /* Session remains usable in this tab. */ }
}

export function forgetSession() {
    memory = ''
    try {
        localStorage.removeItem(sessionStorageKey)
        localStorage.removeItem('user_profile')
    } catch { /* Storage can be disabled. */ }
}

export function discardLegacyBearer() {
    try {
        if (localStorage.getItem('user_token')) {
            localStorage.removeItem('user_token')
            if (!readSession()) localStorage.removeItem('user_profile')
        }
    } catch { /* No persistent login hint. */ }
}
