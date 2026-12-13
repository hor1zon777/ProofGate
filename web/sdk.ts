import type { Options, Widget, Challenge, Update } from './protocol'

const scriptOrigin = new URL((document.currentScript as HTMLScriptElement).src).origin
const mounted = new WeakMap<Element, Widget>()
function render(target: HTMLElement | string, options: Options): Widget {
  const root = typeof target === 'string' ? document.querySelector<HTMLElement>(target) : target
  if (!root || !/^[a-zA-Z0-9_-]{1,80}$/.test(options.site)) throw new Error('PowCaptcha: 站点或容器无效')
  const service = options.service ?? scriptOrigin
  const address = new URL(service)
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(address.hostname)
  if (
    service !== address.origin ||
    !(address.protocol === 'https:' || (loopback && address.protocol === 'http:'))
  ) {
    throw new Error('PowCaptcha: 服务来源无效')
  }
  mounted.get(root)?.destroy()
  const frame = document.createElement('iframe')
  const src = new URL('/frame', service)
  src.searchParams.set('site', options.site)
  src.searchParams.set('parent', location.origin)
  src.searchParams.set('theme', options.theme || 'auto')
  frame.src = src.href
  frame.title = 'PowCaptcha 安全验证'
  frame.referrerPolicy = 'no-referrer'
  frame.width = '330'
  frame.height = '82'
  frame.style.cssText = 'display:block;border:0;max-width:100%;background:transparent;color-scheme:normal'
  const field = document.createElement('input')
  field.type = 'hidden'
  field.name = 'powcaptcha-token'
  root.replaceChildren(frame, field)
  let alive = true,
    ready = false,
    pending = options.mode === 'auto',
    generation = 0
  let controller: AbortController | undefined
  const send = (kind: string, props: object = {}) =>
    frame.contentWindow?.postMessage({ channel: 'pc/1', kind, ...props }, service)
  const issue = async () => {
    field.value = ''
    const seq = ++generation
    controller?.abort()
    controller = new AbortController()
    const signal = controller.signal
    const current = controller
    const timer = setTimeout(() => current.abort(), 12000)
    try {
      let challenge: Challenge
      if (typeof options.challenge === 'function') challenge = await options.challenge(signal)
      else {
        const endpoint = new URL(options.challenge, location.href)
        if (endpoint.origin !== location.origin) throw new Error('挑战地址需与接入网页同源')
        const resp = await fetch(endpoint, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-Pow-Request': '1' },
          body: '{}',
          signal,
          cache: 'no-store',
        })
        const body = await resp.json()
        if (!resp.ok) throw new Error(body.message || '暂时无法获取挑战')
        challenge = body
      }
      if (alive && seq === generation && !signal.aborted) send('challenge', { challenge })
    } catch (err) {
      if (alive && seq === generation)
        send('failure', {
          message: err instanceof Error && !signal.aborted ? err.message : '获取挑战超时，请重试',
        })
    } finally {
      clearTimeout(timer)
    }
  }
  const boot = setTimeout(() => {
    if (alive && !ready) {
      const message = '组件未能加载，请检查站点与来源配置'
      options.onState?.({ phase: 'error', message })
      options.onError?.(message)
    }
  }, 8000)
  const listener = (event: MessageEvent) => {
    if (
      !alive ||
      event.source !== frame.contentWindow ||
      event.origin !== service ||
      event.data?.channel !== 'pc/1'
    )
      return
    const { kind, update, token } = event.data
    if (kind === 'ready') {
      clearTimeout(boot)
      ready = true
      field.value = ''
      if (pending) {
        pending = false
        send('execute')
      }
    } else if (kind === 'request') {
      void issue()
    } else if (kind === 'state' && typeof update?.phase === 'string') {
      const state: Update = update
      if (state.phase === 'solved' && typeof token === 'string' && token.length === 43) {
        field.value = token
        options.onState?.(state)
        options.onSuccess?.(token)
        return
      }
      field.value = ''
      options.onState?.(state)
      if (state.phase === 'error') options.onError?.(state.message || '验证失败')
      if (state.phase === 'expired') options.onExpire?.()
    }
  }
  window.addEventListener('message', listener)
  const widget = {
    reset() {
      generation++
      controller?.abort()
      field.value = ''
      pending = false
      send('reset')
    },
    cancel() {
      generation++
      controller?.abort()
      pending = false
      field.value = ''
      send('cancel')
    },
    execute() {
      if (ready) send('execute')
      else pending = true
    },
    getToken() {
      return field.value
    },
    destroy() {
      if (!alive) return
      mounted.delete(root)
      alive = false
      generation++
      controller?.abort()
      clearTimeout(boot)
      window.removeEventListener('message', listener)
      frame.remove()
      field.remove()
    },
  }
  mounted.set(root, widget)
  return widget
}
window.PowCaptcha = { render }
