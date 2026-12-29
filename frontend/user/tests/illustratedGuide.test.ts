import { test } from 'node:test'
import assert from 'node:assert/strict'
import { currentSection, hasIllustratedGuide, isStepImage } from '../src/views/illustratedGuide.ts'

test('enhances only the three opted-in illustrated articles', () => {
  const html = '<div class="gg-article"></div>'
  for (const slug of ['gemini-pro-login', 'antigravity-sign-in', 'google-account-security']) {
    assert.equal(hasIllustratedGuide(slug, html), true)
    assert.equal(hasIllustratedGuide(slug, '<p>Original article</p>'), false)
  }
  assert.equal(hasIllustratedGuide('another-post', html), false)
})
test('opens only the actual local image, with no URL rewrites', () => {
  const url = '/assets/guide-lens-0123456789ab.webp'
  assert.ok(isStepImage(url, url))
  for (const bad of [null, '', 'https://example.org'+url, url+'?x', url+'#x', url+'/../a', '/uploads/x.webp']) {
    assert.ok(!isStepImage(bad, url))
    assert.ok(!isStepImage(bad, bad))
  }
})
test('scroll marker respects fixed navigation and skipped content', () => {
  assert.equal(currentSection([270, 480, 600], 112), 0)
  assert.equal(currentSection([-130, 112, 520], 112), 1)
  assert.equal(currentSection([-600, -190, 85], 112), 2)
})
