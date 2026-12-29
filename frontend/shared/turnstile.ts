// The entry page and both Vue applications use the same failure and token lifecycle.
type WidgetOptions = {
  sitekey: string
  action?: string
  theme?: 'auto' | 'light'
  language?: string
  size?: 'normal' | 'compact' | 'flexible'
}
type Turnstile = {
  render(element: HTMLElement, options: WidgetOptions & Record<string, unknown>): string
  remove(id: string): void
}
type Status = (message: string, error: boolean) => void
type Proof = (token: string) => void

const slowNotice = 8000
const scriptLimit = 30000
const widgetLimit = 60000
const maxRetries = 3
let pending: Promise<Turnstile> | undefined

// Timers can all run at once when the browser resumes a sleeping tab. Give
// the network a fresh window on return instead of removing a working widget.
function whileVisible(delay: number, callback: () => void) {
  let timer: number | undefined
  let stopped = false
  const cancel = () => {
    stopped = true
    window.clearTimeout(timer)
    document.removeEventListener('visibilitychange', schedule)
  }
  function schedule() {
    window.clearTimeout(timer)
    if (stopped || document.hidden) return
    timer = window.setTimeout(() => {
      if (stopped || document.hidden) return
      cancel()
      callback()
    }, delay)
  }
  document.addEventListener('visibilitychange', schedule)
  schedule()
  return cancel
}

function loadTurnstile(): Promise<Turnstile> {
  const api = () => (window as Window & { turnstile?: Turnstile }).turnstile
  const current = api()
  if (current && typeof current.render === 'function') return Promise.resolve(current)
  if (pending) return pending

  const script = document.createElement('script')
  script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
  script.async = true
  script.dataset.turnstile = '1'
  // Share only a live request. A failed script left in the DOM never fires load again.
  pending = new Promise<Turnstile>((resolve, reject) => {
    let finished = false
    const finish = () => {
      if (finished) return
      finished = true
      stopWaiting()
      script.onload = script.onerror = null
      const loaded = api()
      if (loaded && typeof loaded.render === 'function') resolve(loaded)
      else {
        script.remove()
        reject(new Error('Turnstile unavailable'))
      }
    }
    const stopWaiting = whileVisible(scriptLimit, finish)
    script.onload = script.onerror = finish
    try { document.head.appendChild(script) } catch { finish() }
  }).finally(() => { pending = undefined })
  return pending
}

export function mountTurnstile(
  panel: HTMLElement, options: WidgetOptions, onProof: Proof, status: Status,
) {
  let generation = 0
  let attempts = 0
  let stopWaiting: (() => void) | undefined
  let notice: number | undefined
  let mounted: { id: string; api: Turnstile } | undefined
  let disposed = false

  function stopTimers() {
    stopWaiting?.()
    stopWaiting = undefined
    window.clearTimeout(notice)
    notice = undefined
  }

  function clear() {
    generation++
    stopTimers()
    const old = mounted
    mounted = undefined
    if (old) {
      try { old.api.remove(old.id) } catch { /* A detached iframe may already be gone. */ }
    }
    panel.replaceChildren()
  }

  function start() {
    if (disposed) return
    clear()
    onProof('')
    const version = generation
    const active = () => !disposed && version === generation
    let solved = false
    const fail = (retryable = true) => {
      if (!active() || solved) return
      clear()
      onProof('')
      if (!retryable || attempts >= maxRetries) {
        status('验证未加载，请检查网络后手动刷新。', true)
        return
      }
      attempts++
      status('验证加载失败，正在重试（' + attempts + '/' + maxRetries + '）', true)
      stopWaiting = whileVisible(1000 * 2 ** (attempts - 1), start)
    }
    if (!options.sitekey) {
      fail(false)
      return
    }
    status(attempts ? '正在重新加载验证（' + attempts + '/' + maxRetries + '）' : '正在加载验证…', false)
    // This is a hint only. It never invalidates a pending proof.
    notice = window.setTimeout(() => {
      if (active() && !solved) status('验证加载较慢，仍在等待…', false)
    }, slowNotice)
    loadTurnstile().then(api => {
      if (!active()) return
      // Start a separate watchdog only after the API script is ready. Once
      // interaction begins, rely on Turnstile's own timeout and error events.
      stopWaiting = whileVisible(widgetLimit, () => fail())
      const id = api.render(panel, {
        ...options,
        retry: 'never',
        'refresh-expired': 'never',
        'refresh-timeout': 'never',
        'before-interactive-callback': () => {
          if (!active() || solved) return
          // A visitor solving a visible challenge is not a stalled network request.
          stopTimers()
          status('请按验证框内的提示操作。', false)
        },
        'after-interactive-callback': () => {
          if (!active() || solved) return
          stopTimers()
          status('正在确认验证结果…', false)
        },
        callback: (token: string) => {
          if (!active() || solved) return
          if (!token) return fail()
          solved = true
          attempts = 0
          stopTimers()
          status('', false)
          onProof(token)
        },
        'expired-callback': () => {
          if (!active()) return
          if (solved) start()
          else fail()
        },
        'timeout-callback': () => fail(),
        'unsupported-callback': () => fail(false),
        'error-callback': (code: string) => {
          fail(!['110100', '110110', '110200', '110420', '110430'].includes(String(code)))
          return true
        },
      })
      if (!id) return fail()
      if (active()) mounted = { id, api }
      else api.remove(id)
    }).catch(() => fail())
  }
  function refresh() {
    attempts = 0
    start()
  }
  function destroy() {
    disposed = true
    clear()
    onProof('')
  }
  start()
  return { refresh, destroy }
}

export function mountFormVerification(root: HTMLElement, sitekey: string, action: string | undefined, onProof: Proof) {
  const panel = document.createElement('div')
  const bar = document.createElement('div')
  const text = document.createElement('span')
  const button = document.createElement('button')
  root.replaceChildren(panel, bar)
  panel.style.minHeight = '65px'
  panel.style.maxWidth = '100%'
  bar.append(text, button)
  Object.assign(bar.style, { display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap', maxWidth: '300px', fontSize: '13px', lineHeight: '1.5', marginTop: '4px' })
  text.setAttribute('role', 'status')
  text.setAttribute('aria-live', 'polite')
  text.style.flex = '1 1 110px'
  button.type = 'button'
  button.textContent = '刷新验证'
  button.setAttribute('aria-label', '刷新验证')
  Object.assign(button.style, { cursor: 'pointer', padding: '4px 2px', minHeight: '30px', textDecoration: 'underline', textUnderlineOffset: '3px', fontWeight: '500', color: 'inherit', whiteSpace: 'nowrap' })
  const widget = mountTurnstile(panel, {
    sitekey, ...(action ? { action } : {}), theme: 'auto',
    size: root.clientWidth && root.clientWidth < 300 ? 'compact' : 'normal',
  }, onProof, (message, error) => {
    text.textContent = message
    text.style.color = error ? 'var(--destructive, #b34124)' : 'inherit'
  })
  button.onclick = widget.refresh
  return {
    reset: widget.refresh,
    destroy: () => { button.onclick = null; widget.destroy(); root.replaceChildren() },
  }
}
