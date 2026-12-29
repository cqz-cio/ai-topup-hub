// The web server enforces the entry check. Vue Router must also cross that
// boundary on in-app navigation, before the user fills a form or creates an order.
type EntryRoute = { path: string; fullPath: string; name?: unknown; query?: Record<string, unknown> }

export function createPublicEntryGuard(hasChallenge = () => false) {
    const login = /^\/auth\/login\/?$/i
    const forgot = /^\/auth\/forgot\/?$/i
    const fresh = (path: string) => login.test(path) || forgot.test(path)
    const protectedPath = /^\/(?:auth\/(?:login|register|forgot|(?:google|telegram)\/callback)|cart|checkout|pay|me(?:\/.*)?|reseller(?:\/.*)?|(?:orders|recharge-orders)\/[^/]+|guest\/orders(?:\/[^/]+)?)\/?$/i
    let generation = 0
    // A history restore may skip both the router and the HTTP request.
    if (typeof window !== 'undefined' && window.location.hostname === 'www.qzweb.cloud') {
        window.addEventListener('pageshow', event => {
            if (event.persisted && fresh(window.location.pathname)) window.location.reload()
        })
        // Intercept a history traversal before Vue Router can undo the new
        // history position when a normal navigation guard returns false.
        window.addEventListener('popstate', event => {
            if (!fresh(window.location.pathname)) return
            event.stopImmediatePropagation()
            window.location.reload()
        }, true)
    }
    return async (to: EntryRoute, from: EntryRoute) => {
        const current = ++generation
        if (window.location.hostname !== 'www.qzweb.cloud' || !protectedPath.test(to.path)) return true
        if (fresh(to.path)) {
            const page = login.test(to.path) ? login : forgot
            // Allow the verified document to mount, including query cleanup within it.
            // A redirect from /me on initial load also has no from.name.
            if (page.test(from.path) || (!from.name && page.test(window.location.pathname))) return true
            // Continue an actual provider challenge held in memory, never a URL marker alone.
            if (page === login && ((from.path === '/auth/google/callback' && to.query?.google2fa === '1')
                || (from.path === '/auth/telegram/callback' && to.query?.tg2fa === '1')) && hasChallenge()) return true
            const dest = new URL(to.fullPath, window.location.origin)
            if (dest.origin !== window.location.origin || !page.test(dest.pathname)) return false
            if (dest.href === window.location.href) window.location.reload()
            else if (!from.name) window.location.replace(dest.href)
            else window.location.assign(dest.href)
            return false
        }
        if (!from.name || protectedPath.test(from.path) || from.path === '/redeem') return true

        const dest = new URL(to.fullPath, window.location.origin)
        if (dest.origin !== window.location.origin || !protectedPath.test(dest.pathname)) return false
        const controller = new AbortController()
        const timer = setTimeout(() => controller.abort(), 3500)
        try {
            const reply = await fetch('/__pi_entry/ready', {
                cache: 'no-store', credentials: 'same-origin', redirect: 'error', signal: controller.signal,
            })
            if (reply.ok) return current === generation
        } catch {
            // A failed check falls back to the same protected document as a direct visit.
        } finally {
            clearTimeout(timer)
        }
        if (current === generation) window.location.assign(dest.href)
        return false
    }
}
