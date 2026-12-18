import type { Options, Widget, Challenge, Update, Mode } from './protocol'

const scriptOrigin = new URL((document.currentScript as HTMLScriptElement).src).origin
const mounted = new WeakMap<Element, Widget>()
function render(target: HTMLElement | string, options: Options): Widget {
  const root = typeof target === 'string' ? document.querySelector<HTMLElement>(target) : target
  if (!root || !/^[a-zA-Z0-9_-]{1,80}$/.test(options.site)) throw new Error('ProofGate: 站点或容器无效')
  const service = options.service ?? scriptOrigin
  const address = new URL(service)
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(address.hostname)
  if (
    service !== address.origin ||
    !(address.protocol === 'https:' || (loopback && address.protocol === 'http:'))
  ) {
    throw new Error('ProofGate: 服务来源无效')
  }
  const hasTrigger = options.trigger !== undefined && options.trigger !== null
  const trigger = hasTrigger
    ? typeof options.trigger === 'string'
      ? document.querySelector(options.trigger)
      : options.trigger
    : null
  if (hasTrigger && (!(trigger instanceof HTMLButtonElement) || root.contains(trigger)))
    throw new Error('ProofGate: 请指定容器之外的验证按钮')
  const button = trigger instanceof HTMLButtonElement ? trigger : null
  const buttonMode = !!button
  const form = button?.type === 'submit' ? button.form : null
  const en =
    options.language === 'en' ||
    (options.language === 'auto' && !navigator.language.toLowerCase().startsWith('zh'))
  mounted.get(root)?.destroy()
  const frame = document.createElement('iframe')
  const src = new URL('/frame', service)
  src.searchParams.set('site', options.site)
  src.searchParams.set('parent', location.origin)
  src.searchParams.set('theme', options.theme || 'auto')
  src.searchParams.set('lang', en ? 'en' : 'zh-CN')
  src.searchParams.set('size', options.size || 'site')
  if (buttonMode) src.searchParams.set('trigger', '1')
  frame.src = src.href
  frame.title = en ? 'ProofGate verification' : 'ProofGate 安全验证'
  frame.referrerPolicy = 'no-referrer'
  frame.width = options.size === 'compact' ? '258' : '330'
  frame.height = options.size === 'compact' ? '60' : '82'
  const visibleFrameStyle = 'display:block;border:0;max-width:100%;background:transparent;color-scheme:normal'
  const hiddenFrameStyle =
    visibleFrameStyle +
    ';position:absolute;clip-path:inset(50%);height:1px;width:1px;overflow:hidden;pointer-events:none'
  function setFrameHidden(hidden: boolean) {
    frame.style.cssText = hidden ? hiddenFrameStyle : visibleFrameStyle
    if (hidden) {
      frame.tabIndex = -1
      frame.setAttribute('aria-hidden', 'true')
    } else {
      frame.removeAttribute('tabindex')
      frame.removeAttribute('aria-hidden')
    }
  }
  const field = document.createElement('input')
  field.type = 'hidden'
  field.name = 'proofgate-token'
  const status = document.createElement('span'),
    renew = document.createElement('button'),
    alternative = document.createElement('button')
  status.setAttribute('role', 'status')
  status.setAttribute('aria-live', 'polite')
  alternative.type = 'button'
  alternative.textContent = en ? 'Use another method' : '使用其他验证方式'
  renew.type = 'button'
  renew.textContent = en ? 'Try again' : '重新验证'
  renew.hidden = true
  root.replaceChildren(frame, field)
  setFrameHidden(!buttonMode)
  if (options.onAlternative) root.append(alternative)
  let resolvedMode: Mode = 'click'
  const isInvisible = () => !buttonMode && resolvedMode === 'invisible'
  let continueSubmit = false
  let phase: Update['phase'] = 'ready'
  function announce(state: Update) {
    phase = state.phase
    const retry = ['expired', 'cancelled', 'error'].includes(phase)
    if (retry) continueSubmit = false
    if (isInvisible()) {
      const text: Record<string, string> = en
        ? {
            solved: 'Verification complete',
            ready: '',
            cancelled: 'Verification cancelled',
            expired: 'Verification expired',
            error: 'Verification failed',
          }
        : {
            solved: '验证通过',
            ready: '',
            cancelled: '验证已取消',
            expired: '验证已过期',
            error: '验证未完成',
          }
      status.textContent =
        state.message || text[phase] || (en ? 'Verifying on this device…' : '正在本机验证…')
      renew.hidden = !retry
    }
    options.onState?.(state)
    if (phase === 'error')
      options.onError?.(state.message || (en ? 'Verification failed' : '验证失败'), state.code)
    if (phase === 'expired') {
      const seq = generation
      options.onExpire?.()
      if (
        alive &&
        options.refresh === 'auto' &&
        seq === generation &&
        !buttonMode &&
        !document.hidden
      )
        send('execute')
    }
  }
  let alive = true,
    ready = false,
    pending = false,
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
    let code = ''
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
          redirect: 'error',
        })
        const body = await resp.json()
        if (!resp.ok) {
          code = String(body.code || '')
          throw new Error(body.message || '暂时无法获取挑战')
        }
        challenge = body
      }
      if (alive && seq === generation && !signal.aborted) send('challenge', { challenge })
    } catch (err) {
      if (alive && seq === generation)
        send('failure', {
          code,
          message: err instanceof Error && !signal.aborted ? err.message : '获取挑战超时，请重试',
        })
    } finally {
      clearTimeout(timer)
    }
  }
  const boot = setTimeout(() => {
    if (alive && !ready) {
      announce({
        phase: 'error',
        message: en
          ? 'Unable to load verification. Check the site origin.'
          : '组件未能加载，请检查站点与来源配置',
      })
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
    if (kind === 'size' && !options.size) {
      const compact = event.data.size === 'compact'
      frame.width = compact ? '258' : '330'
      frame.height = compact ? '60' : '82'
    } else if (kind === 'ready') {
      clearTimeout(boot)
      ready = true
      field.value = ''
      if (!buttonMode) {
        const serverMode = event.data.mode
        resolvedMode =
          serverMode === 'auto' || serverMode === 'managed' || serverMode === 'invisible'
            ? serverMode
            : 'click'
        if (resolvedMode === 'invisible') {
          setFrameHidden(true)
          status.style.cssText = 'display:block;font-size:13px;line-height:1.5;color:inherit'
          if (!status.isConnected) {
            if (alternative.isConnected) root.insertBefore(status, alternative)
            else root.append(status)
          }
          if (!renew.isConnected) {
            if (alternative.isConnected) root.insertBefore(renew, alternative)
            else root.append(renew)
          }
        } else {
          setFrameHidden(false)
        }
        if (['auto', 'managed', 'invisible'].includes(resolvedMode)) pending = true
      }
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
        const submit = continueSubmit
        continueSubmit = false
        announce(state)
        options.onSuccess?.(token)
        if (submit && alive && field.value === token && form && button && button.form === form)
          form.requestSubmit(button)
        return
      }
      field.value = ''
      announce(state)
    }
  }
  window.addEventListener('message', listener)
  const submit = (e: SubmitEvent) => {
    if ((e.submitter && e.submitter !== button) || field.value) return
    e.preventDefault()
    e.stopImmediatePropagation()
    continueSubmit = true
    widget.execute()
  }
  const triggerClick = (e: MouseEvent) => {
    if (field.value) return
    e.preventDefault()
    widget.execute()
  }
  const widget: Widget = {
    reset() {
      generation++
      controller?.abort()
      field.value = ''
      pending = continueSubmit = false
      send('reset')
    },
    cancel() {
      generation++
      controller?.abort()
      pending = continueSubmit = false
      field.value = ''
      send('cancel')
    },
    execute() {
      if (!alive || field.value || ['working', 'paused', 'solving', 'issuing'].includes(phase)) return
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
      form?.removeEventListener('submit', submit, true)
      button?.removeEventListener('click', triggerClick, true)
      status.remove()
      renew.remove()
      alternative.remove()
      frame.remove()
      field.remove()
    },
  }
  renew.onclick = () => widget.execute()
  alternative.onclick = () => {
    widget.cancel()
    options.onAlternative?.()
  }
  if (form) form.addEventListener('submit', submit, true)
  else button?.addEventListener('click', triggerClick, true)
  mounted.set(root, widget)
  return widget
}
window.ProofGate = { render, version: '1.4.1' }
