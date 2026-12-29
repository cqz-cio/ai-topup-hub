import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mountTurnstile } from '../../shared/turnstile.ts'

test('Turnstile uses a bounded retry budget and never accepts stale proofs', async t => {
  let ms = 0
  let nextID = 0
  const timers = new Map<number, { due: number, resolve: () => void }>()
  const fire = async (delay: number) => {
    const end = ms + delay
    const flush = () => new Promise(resolve => setImmediate(resolve))
    await flush()
    while (true) {
      const item = [...timers].sort((a, b) => a[1].due - b[1].due)[0]
      if (!item || item[1].due > end) break
      timers.delete(item[0])
      ms = item[1].due
      item[1].resolve()
      await flush()
    }
    ms = end
  }
  const scripts: any[] = []
  const calls: any[] = []
  const removed: string[] = []
  const proofs: string[] = []
  const messages: string[] = []
  const win = {
    turnstile: undefined as any,
    setTimeout(resolve: () => void, delay: number) {
      timers.set(++nextID, { due: ms + delay, resolve })
      return nextID
    },
    clearTimeout(id: number) { timers.delete(id) },
  }
  const visibility = new Set<() => void>()
  const doc = {
    hidden: false,
    addEventListener(type: string, fn: () => void) { assert.equal(type, 'visibilitychange'); visibility.add(fn) },
    removeEventListener(type: string, fn: () => void) { assert.equal(type, 'visibilitychange'); visibility.delete(fn) },
    head: { appendChild: (s: any) => scripts.push(s) },
    createElement: () => ({ dataset: {}, removed: false, remove() { this.removed = true } }),
  }
  const hide = (hidden: boolean) => {
    doc.hidden = hidden
    for (const listener of [...visibility]) listener()
  }
  for (const [key, value] of Object.entries({ window: win, document: doc })) {
    const prior = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { value, configurable: true })
    t.after(() => { if (prior) Object.defineProperty(globalThis, key, prior); else Reflect.deleteProperty(globalThis, key) })
  }
  t.mock.method(Date, 'now', () => ms)
  const panel = { replaceChildren() {} } as unknown as HTMLElement
  const start = () => mountTurnstile(panel, { sitekey: 'demo', action: 'password_recovery' },
    p => proofs.push(p), s => messages.push(s))
  const widget = start()
  const second = start()
  assert.equal(scripts.length, 1)
  second.destroy()
  await fire(8000)
  assert.match(messages.at(-1)!, /仍在等待/)
  assert.equal(scripts[0].removed, false)
  hide(true)
  await fire(180000)
  hide(false)
  await fire(29999)
  assert.equal(scripts[0].removed, false)
  await fire(1)
  assert.equal(scripts[0].removed, true)
  for (const delay of [1000, 2000, 4000]) {
    await fire(delay)
    scripts.at(-1).onerror()
    await fire(0)
  }
  await fire(90000)
  assert.equal(scripts.length, 4)
  assert.ok(scripts.every(s => s.removed))
  assert.match(messages.at(-1)!, /手动刷新/)
  widget.refresh()
  await fire(29000)
  assert.equal(scripts.at(-1).removed, false)
  assert.equal(scripts.length, 5)
  win.turnstile = {
    render(_: unknown, o: any) { calls.push(o); return String(calls.length) },
    remove(id: string) { removed.push(id) },
  }
  scripts.at(-1).onload()
  await fire(0)
  assert.equal(calls[0].action, 'password_recovery')
  assert.equal(calls[0].retry, 'never')
  await fire(59999)
  assert.deepEqual(removed, [])
  await fire(1)
  assert.deepEqual(removed, ['1'])
  await fire(1000)
  calls[0].callback('stale')
  assert.equal(proofs.at(-1), '')
  calls[1]['before-interactive-callback']()
  await fire(150000)
  assert.equal(calls.length, 2)
  calls[1]['after-interactive-callback']()
  await fire(90000)
  assert.equal(calls.length, 2)
  calls[1].callback('ok')
  assert.equal(proofs.at(-1), 'ok')
  calls[1]['expired-callback']()
  await fire(0)
  assert.equal(proofs.at(-1), '')
  assert.equal(calls.length, 3)
  calls[2]['error-callback']('200500')
  widget.refresh()
  await fire(1500)
  assert.equal(calls.length, 4)
  calls[3]['timeout-callback']()
  await fire(1000)
  assert.equal(calls.length, 5)
  calls[4]['error-callback']('110200')
  await fire(60000)
  assert.equal(calls.length, 5)
  widget.refresh()
  await fire(0)
  calls[5]['error-callback']('200500')
  widget.destroy()
  calls[5].callback('late')
  await fire(60000)
  assert.equal(calls.length, 6)
  assert.equal(timers.size, 0)
  assert.deepEqual(proofs.filter(Boolean), ['ok'])
  assert.equal(visibility.size, 0)
  const slow = start()
  await fire(9000)
  hide(true)
  await fire(180000)
  hide(false)
  await fire(59000)
  assert.equal(calls.length, 7)
  calls[6].callback('slow')
  await fire(120000)
  assert.equal(proofs.at(-1), 'slow')
  slow.destroy()
  assert.equal(visibility.size, 0)
  assert.equal(timers.size, 0)
})
