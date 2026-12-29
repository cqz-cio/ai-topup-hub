// A registration view is measurable only with a server-issued HttpOnly marker.
// Neither hash nor source arguments are evidence of eligibility for X pricing.
export function observeXRegistration(browser: Window = window): () => void {
  const doc = browser.document
  const nav = browser.navigator as Navigator & { globalPrivacyControl?: boolean }
  const eligible = () => browser.location.origin === 'https://www.qzweb.cloud'
    && browser.location.pathname === '/auth/register' && browser.location.hash === '#x'
    && nav.doNotTrack !== '1' && !nav.globalPrivacyControl
  const stop = () => doc.removeEventListener('visibilitychange', show)
  async function send() {
    const options: RequestInit = {
      method: 'POST', credentials: 'same-origin', mode: 'same-origin', redirect: 'error',
      referrerPolicy: 'no-referrer', keepalive: true, cache: 'no-store',
    }
    const res = await browser.fetch('/api/v1/public/x-channel/arrival', {
      ...options, headers: { 'X-Qz-X-Arrival': '1' },
    })
    // Only the first accepted view sets the existing rolling traffic source.
    if (res.status !== 201 || nav.doNotTrack === '1' || nav.globalPrivacyControl) return
    await browser.fetch('/api/v1/public/traffic/visit', {
      ...options, headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ source: 'x', product: false }),
    })
  }
  function show() {
    if (doc.visibilityState !== 'visible') return
    stop()
    if (eligible()) void send().catch(() => {}) // analytics never gates the form
  }
  if (eligible()) {
    doc.addEventListener('visibilitychange', show)
    show()
  }
  return stop
}
