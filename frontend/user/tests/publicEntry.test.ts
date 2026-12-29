import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createPublicEntryGuard } from '../src/utils/publicEntry.ts'

const route = (fullPath: string) => ({ name: 'test', path: fullPath.split(/[?#]/)[0]!, fullPath })

test('public and protected document navigation', async t => {
    const original = Object.getOwnPropertyDescriptor(globalThis, 'window')
    const originalFetch = globalThis.fetch
    const calls: string[] = []
    const redirects: string[] = []
    const replacements: string[] = []
    const origin = 'https://www.qzweb.cloud'
    let show!: (e: { persisted: boolean }) => void
    let pop!: (e: { stopImmediatePropagation: () => void }) => void
    let reloads = 0
    const location = {
        hostname: 'www.qzweb.cloud', origin, pathname: '/', href: origin + '/',
        assign: (u: string) => redirects.push(u), reload: () => reloads++,
        replace: (u: string) => replacements.push(u),
    }
    const addEventListener = (name: string, cb: typeof show & typeof pop, capture?: boolean) => {
        if (name === 'pageshow') show = cb
        else {
            assert.equal(name, 'popstate')
            assert.equal(capture, true)
            pop = cb
        }
    }
    Object.defineProperty(globalThis, 'window', { configurable: true, value: { location, addEventListener } })
    t.after(() => {
        if (original) Object.defineProperty(globalThis, 'window', original)
        else Reflect.deleteProperty(globalThis, 'window')
        globalThis.fetch = originalFetch
    })
    let pending = false
    const guard = createPublicEntryGuard(() => pending)
    const go = (to: string, from = '/') => guard(route(to), route(from))
    globalThis.fetch = async (input, options) => {
        calls.push(String(input))
        assert.equal(options?.cache, 'no-store')
        assert.equal(options?.credentials, 'same-origin')
        assert.equal(options?.redirect, 'error')
        return new Response(null, { status: 401 })
    }
    for (const path of ['/', '/blog', '/blog/hello', '/products/x', '/categories/y', '/notice', '/privacy', '/terms', '/about']) {
        assert.equal(await go(path), true)
    }
    assert.equal(await go('/pay', '/checkout'), true)
    assert.equal(await go('/checkout', '/cart'), true)
    assert.equal(calls.length, 0)
    for (const path of ['/auth/register', '/auth/forgot', '/cart', '/checkout?mode=buynow#top',
        '/pay', '/me/orders', '/guest/orders', '/orders/demo', '/recharge-orders/demo', '/reseller/site']) {
        assert.equal(await go(path, '/products/a'), false)
        assert.equal(redirects.at(-1), origin + path)
    }
    assert.equal(calls.length, 9)
    assert.ok(calls.every(s => s === '/__pi_entry/ready'))
    assert.equal(await guard({ ...route('/checkout'), fullPath: '//external.invalid/checkout' }, route('/')), false)
    assert.equal(redirects.length, 10)
    globalThis.fetch = async () => new Response(null, { status: 204 })
    assert.equal(await go('/auth/register'), true)
    assert.equal(redirects.length, 10)
    globalThis.fetch = async () => { throw new Error('offline') }
    assert.equal(await go('/checkout'), false)
    assert.equal(redirects.length, 11)
    let finish!: (r: Response) => void
    globalThis.fetch = () => new Promise(resolve => { finish = resolve })
    const late = go('/checkout')
    await go('/blog')
    finish(new Response(null, { status: 401 }))
    assert.equal(await late, false)
    assert.equal(redirects.length, 11)

    // A valid general entry pass cannot skip the login document.
    globalThis.fetch = async input => {
        calls.push(String(input))
        return new Response(null, { status: 204 })
    }
    const target = '/auth/login?redirect=%2Fme%2Forders#next'
    for (const from of ['/', '/products/a', '/cart', '/auth/register', '/auth/forgot', '/redeem', '/me/orders']) {
        assert.equal(await go(target, from), false)
        assert.equal(redirects.at(-1), origin + target)
    }
    assert.equal(await go('/AUTH/login/'), false)
    assert.equal(await guard({ ...route('/auth/login'), fullPath: '//external.invalid/auth/login' }, route('/')), false)
    assert.equal(redirects.length, 19)
    assert.equal(calls.length, 9)
    const initial = { path: '/', fullPath: '/' }
    location.pathname = '/me'
    assert.equal(await guard(route(target), initial), false)
    assert.deepEqual(replacements, [origin + target])
    location.pathname = '/auth/login'
    location.href = origin + target
    assert.equal(await guard(route(target), initial), true)
    assert.equal(await go('/auth/login', '/auth/login?reason=password_changed'), true)
    assert.equal(await go(target, '/blog'), false)
    assert.equal(reloads, 1)
    show({ persisted: false })
    show({ persisted: true })
    assert.equal(reloads, 2)
    let stopped = 0
    const event = { stopImmediatePropagation: () => stopped++ }
    pop(event)
    assert.equal(stopped, 1)
    assert.equal(reloads, 3)
    for (const from of ['/', '/auth/login', '/auth/register', '/cart']) {
        assert.equal(await go('/auth/forgot', from), false)
        assert.equal(redirects.at(-1), origin + '/auth/forgot')
    }
    location.pathname = '/auth/forgot'
    assert.equal(await guard(route('/auth/forgot'), initial), true)
    assert.equal(await go('/AUTH/Forgot/', '/auth/login'), false)
    show({ persisted: true })
    pop(event)
    assert.equal(stopped, 2)
    assert.equal(reloads, 5)
    location.pathname = '/blog'
    show({ persisted: true })
    pop(event)
    assert.equal(stopped, 2)
    assert.equal(reloads, 5)
    for (const [provider, key] of [['google', 'google2fa'], ['telegram', 'tg2fa']] as const) {
        const callback = route('/auth/' + provider + '/callback')
        const resume = { ...route('/auth/login?' + key + '=1'), query: { [key]: '1' } }
        pending = false
        assert.equal(await guard(resume, callback), false)
        pending = true
        assert.equal(await guard({ ...resume, ...route('/auth/forgot') }, callback), false)
        assert.equal(await guard(resume, callback), true)
        assert.equal(await guard(resume, route('/')), false)
        assert.equal(await guard(route('/auth/login'), callback), false)
    }
    location.hostname = 'localhost'
    assert.equal(await go('/auth/login'), true)
})
