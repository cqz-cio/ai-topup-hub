import assert from 'node:assert/strict'
import test from 'node:test'
import { createNoticeSession, isStoreEntryRoute, selectEntryPanel } from '../src/components/announcements/entryNotice.ts'
import { paymentNoticeCopy } from '../src/components/announcements/paymentNoticeCopy.ts'

const pending = { route: 'home', listMode: false, paymentVersion: 'pause-1', receipt: null, guideVersion: 'cms-a', autoShowGuide: true }
const dismissed = { ...pending, receipt: { payment: 'pause-1', guide: 'cms-a' } }

test('offer the independent payment notice on shopping entry routes even when the guide is absent or dismissed', () => {
  for (const route of ['home', 'products', 'category-products', 'product-detail']) {
    assert.equal(isStoreEntryRoute(route), true)
    assert.equal(selectEntryPanel({ ...pending, route }), 'payment')
    assert.equal(selectEntryPanel({ ...pending, route, guideVersion: '', autoShowGuide: false }), 'payment')
  }
})
test('never interrupt checkout, payments, account, support, redemption or order lookup', () => {
  for (const route of ['checkout','payment','cart','personal-center','guest-orders','redemption','about','login', undefined, Symbol()]) {
    assert.equal(isStoreEntryRoute(route), false)
    assert.equal(selectEntryPanel({ ...pending, route, listMode: true }), null)
  }
})
test('refresh and navigation do not queue the same original guide after closing the payment notice', () => {
  for (const route of ['home','products','category-products','product-detail']) {
    assert.equal(selectEntryPanel({ ...dismissed, route, listMode: true }), null)
  }
  assert.equal(selectEntryPanel({ ...dismissed, paymentVersion: 'pause-2' }), 'payment')
  assert.equal(selectEntryPanel({ ...dismissed, guideVersion: 'cms-b' }), 'guide')
  assert.equal(selectEntryPanel({ ...dismissed, guideVersion: 'cms-b', autoShowGuide: false }), null)
})
test('with the payment notice off or on a reseller, preserve the CMS route, version and dismissal rules', () => {
  const off = { ...dismissed, paymentVersion: '' }
  assert.equal(selectEntryPanel(off), 'guide')
  assert.equal(selectEntryPanel({ ...off, autoShowGuide: false }), null)
  assert.equal(selectEntryPanel({ ...off, guideVersion: '' }), null)
  for (const route of ['products','category-products']) {
    assert.equal(selectEntryPanel({ ...off, route, listMode: true }), 'guide')
    assert.equal(selectEntryPanel({ ...off, route, listMode: false }), null)
  }
  assert.equal(selectEntryPanel({ ...off, route: 'product-detail', listMode: true }), null)
})
test('the payment receipt survives a reload without overwriting the CMS dismissal records', () => {
  const data = new Map([['announcement_closed','previous'],['announcement_dismiss','keep']])
  const get = () => ({ getItem: (k:string) => data.get(k) ?? null, setItem: (k:string,v:string) => { data.set(k,v) } })
  const session = createNoticeSession(get)
  assert.equal(session.read(), null)
  session.dismiss('pause-1','cms-a')
  assert.deepEqual(createNoticeSession(get).read(), dismissed.receipt)
  assert.equal(data.get('announcement_closed'), 'previous')
  assert.equal(data.get('announcement_dismiss'), 'keep')
  assert.equal(data.size, 3)
})
test('invalid or unavailable browser storage does not prevent dismissal', () => {
  for (const raw of ['broken','{}','true','{"payment":1,"guide":"old"}']) {
    const s = createNoticeSession(() => ({ getItem: () => raw, setItem: () => { throw Error('quota') } }))
    assert.equal(s.read(),null); s.dismiss('pause',''); assert.deepEqual(s.read(),{ payment:'pause', guide:'' })
  }
  const s = createNoticeSession(() => { throw Error('denied') })
  assert.equal(s.read(),null); s.dismiss('pause','cms'); assert.deepEqual(s.read(),{ payment:'pause',guide:'cms' })
})
test('all supported locales describe the temporary closure and give an estimate', () => {
  assert.equal(paymentNoticeCopy('zh-CN').intro,'如需充值或付款，请联系人工客服。')
  assert.match(paymentNoticeCopy('zh-CN').estimate,/预计一周内/)
  assert.match(paymentNoticeCopy('zh-TW').estimate,/預計一週內/)
  assert.match(paymentNoticeCopy('en-US').estimate,/expect.*within a week/)
  assert.equal(paymentNoticeCopy('unknown'), paymentNoticeCopy('zh-CN'))
})
