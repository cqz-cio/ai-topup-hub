import { test } from 'node:test'
import assert from 'node:assert/strict'
import { observeXRegistration } from '../src/utils/xChannel.ts'

function fixture(status = 201) {
  const calls: Array<[string, RequestInit]> = []
  const doc = Object.assign(new EventTarget(), { visibilityState: 'visible' })
  const url = new URL('https://www.qzweb.cloud/auth/register?utm_content=ignored#x')
  const navigator = { doNotTrack: '0', globalPrivacyControl: false }
  const browser = {
    navigator, location: url, document: doc,
    async fetch(path: string, opts: RequestInit) {
      calls.push([path, opts])
      if (!status) throw new Error('offline')
      return { status }
    },
  }
  return { calls, doc, url, navigator, start: () => observeXRegistration(browser as unknown as Window) }
}

test('visible X registration sends no URL, referrer or account data and counts only a new flow', async () => {
  const f = fixture()
  f.doc.visibilityState = 'hidden'
  f.start()
  assert.equal(f.calls.length, 0)
  f.doc.visibilityState = 'visible'
  for (let i = 0; i < 3; i++) f.doc.dispatchEvent(new Event('visibilitychange'))
  await Promise.resolve()
  assert.deepEqual(f.calls.map(([path]) => path), ['/api/v1/public/x-channel/arrival', '/api/v1/public/traffic/visit'])
  for (const [, opts] of f.calls) {
    assert.equal(opts.referrerPolicy, 'no-referrer')
    assert.equal(opts.credentials, 'same-origin')
    assert.equal(opts.redirect, 'error')
    assert.equal(opts.method, 'POST')
  }
  assert.equal(f.calls[0]![1].body, undefined)
  assert.equal(f.calls[1]![1].body, '{"source":"x","product":false}')
  assert.ok(!JSON.stringify(f.calls).includes('ignored'))
})

test('private, non-registration and unmounted pages are left alone', () => {
  for (const key of ['dnt', 'gpc', 'domain', 'hash', 'page', 'unmounted', 'navigated']) {
    const f = fixture()
    if (key === 'dnt') f.navigator.doNotTrack = '1'
    if (key === 'gpc') f.navigator.globalPrivacyControl = true
    if (key === 'domain') f.url.hostname = 'example.invalid'
    if (key === 'hash') f.url.hash = ''
    if (key === 'page') f.url.pathname = '/products'
    if (key === 'unmounted' || key === 'navigated') f.doc.visibilityState = 'hidden'
    const stop = f.start()
    if (key === 'unmounted') stop()
    if (key === 'navigated') f.url.hash = ''
    f.doc.visibilityState = 'visible'
    f.doc.dispatchEvent(new Event('visibilitychange'))
    assert.equal(f.calls.length, 0, key)
  }
})

test('refreshes, rejected markers and analytics failures do not reassign traffic', async () => {
  for (const status of [204, 400, 503, 0]) {
    const f = fixture(status)
    f.start()
    await Promise.resolve()
    assert.equal(f.calls.length, 1)
  }
})
