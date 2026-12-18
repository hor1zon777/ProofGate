import type { Challenge, Mode, Phase, Solution, Update } from './protocol'
import './frame.css'

const params = new URLSearchParams(location.search)
const target = params.get('parent') || ''
const site = params.get('site')
const buttonTrigger = params.get('trigger') === '1'
const root = document.querySelector<HTMLElement>('#app')!
const theme = params.get('theme')
const en = params.get('lang') === 'en'
const validModes = new Set<Mode>(['click', 'auto', 'managed', 'invisible'])
let mode: Mode = 'click'
document.documentElement.lang = en ? 'en' : 'zh-CN'
const scheme = matchMedia('(prefers-color-scheme:dark)')
function paint() {
  document.documentElement.classList.toggle(
    'dark',
    theme === 'dark' || (theme === 'auto' && scheme.matches),
  )
}
scheme.addEventListener('change', paint)
paint()
if (params.get('size') === 'compact') document.documentElement.classList.add('compact')
let pending: Challenge | undefined
root.innerHTML = `<button type="button" class="widget">
  <span class="selector" aria-hidden="true">
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2.6">
      <path pathLength="1" d="m5 12 4 4 10-10"/>
    </svg>
  </span>
  <span class="caption" aria-live="polite"><b></b><small></small></span>
  <span class="emblem"><img src="/mark.svg" alt=""/><strong>ProofGate</strong></span>
</button>`
const button = root.querySelector('button')!
async function loadAppearance(): Promise<{ mode: Mode; size?: 'normal' | 'compact' }> {
  if (!site) return { mode: 'click' }
  const ac = new AbortController()
  const timeout = window.setTimeout(() => ac.abort(), 4000)
  try {
    const res = await fetch('/v1/appearance/' + encodeURIComponent(site), {
      credentials: 'omit',
      cache: 'no-store',
      signal: ac.signal,
    })
    if (!res.ok) return { mode: 'click' }
    const view = await res.json()
    const nextMode: Mode = validModes.has(view.mode) ? view.mode : 'click'
    mode = nextMode
    const size = view.size === 'compact' ? 'compact' : view.size === 'normal' ? 'normal' : undefined
    if (params.get('size') === 'site' && size) {
      document.documentElement.classList.toggle('compact', size === 'compact')
    }
    if (view.brand) root.querySelector('strong')!.textContent = view.brand
    if (view.logo?.startsWith('data:image/png;base64,')) root.querySelector('img')!.src = view.logo
    if (/^#[0-9a-f]{6}$/i.test(view.color)) root.style.setProperty('--primary', view.color)
    return { mode: nextMode, size }
  } catch {
    return { mode: 'click' }
  } finally {
    clearTimeout(timeout)
  }
}
const labels: Record<Phase, [string, string]> = en
  ? {
      ready: ['Click to verify', 'Proof of work'],
      confirm: ['Click to continue', 'Additional computation'],
      issuing: ['Preparing…', 'Please wait'],
      working: ['Verifying…', 'Click to cancel'],
      paused: ['Paused', 'Return to continue'],
      cancelled: ['Cancelled', 'Click to restart'],
      solving: ['Checking…', 'Almost done'],
      solved: ['Verified', 'Proof accepted'],
      expired: ['Expired', 'Click to try again'],
      error: ['Try again', 'Verification failed'],
    }
  : {
      confirm: ['点击继续验证', '需要额外计算'],
      ready: ['点击验证', '安全检查 · 工作量证明'],
      issuing: ['正在获取挑战', '请稍候'],
      working: ['正在验证', '在本机计算 · 点击取消'],
      paused: ['已暂停', '页面可见后继续'],
      cancelled: ['已取消', '点击重新开始'],
      solving: ['正在校验结果', '即将完成'],
      solved: ['验证通过', '工作量证明已完成'],
      expired: ['验证已过期', '点击重新验证'],
      error: ['点击重试', '验证未完成'],
    }
let phase: Phase = 'ready',
  generation = 0,
  timer: number | undefined,
  worker: Worker | undefined,
  request: AbortController | undefined
const send = (kind: string, extra: object = {}) =>
  parent.postMessage({ channel: 'pc/1', kind, ...extra }, target)
function show(
  next: Phase,
  details: {
    message?: string
    code?: string
    ms?: number
    waitMs?: number
    timings?: Update['timings']
    id?: string
    algorithm?: string
  } = {},
  token?: string,
) {
  phase = next
  button.dataset.state = next
  button.disabled = ['solving', 'solved', 'issuing', 'paused'].includes(next)
  root.querySelector('b')!.textContent = labels[next][0]
  const small = root.querySelector('small')!
  button.setAttribute('aria-label', labels[next][0] + ' · ' + (details.message || labels[next][1]))
  small.textContent = details.message || labels[next][1]
  small.title = small.textContent
  if (target && parent !== window) send('state', { update: { phase, ...details }, token })
}
const mobile = matchMedia('(pointer:coarse)').matches
let requestedAt = 0
let timings: NonNullable<Update['timings']> = { issueMs: 0, wasmMs: 0, pausedMs: 0, verifyMs: 0 }
let pausedAt: number | undefined, loadingAt: number | undefined, checkingAt: number | undefined
let expiry: number | undefined
function finishStage(stage: 'wasmMs' | 'pausedMs' | 'verifyMs') {
  const at = stage === 'wasmMs' ? loadingAt : stage === 'pausedMs' ? pausedAt : checkingAt
  if (at !== undefined)
    timings[stage] = Math.min(3600000, timings[stage] + Math.round(performance.now() - at))
  if (stage === 'wasmMs') loadingAt = undefined
  else if (stage === 'pausedMs') pausedAt = undefined
  else checkingAt = undefined
}
function expire() {
  stop()
  show('expired')
}
function remainingMs({ parameters: p }: Challenge) {
  // Older servers only supplied an absolute expiry. New challenges include
  // the signed issue time. Count the entire request against that lifetime.
  const expires = p.expiresAt * 1000
  if (p.data.issuedAtMs === undefined) return expires - Date.now()
  return expires - Number(p.data.issuedAtMs) - (performance.now() - requestedAt)
}
function expired(c: Challenge) {
  if (remainingMs(c) > 0) return false
  expire()
  return true
}
const tier = mobile
  ? ((navigator as Navigator & { deviceMemory?: number }).deviceMemory ?? Infinity) <= 2
    ? 'limited'
    : 'mobile'
  : 'desktop'
let job:
  | {
      challenge: Challenge
      elapsed: number
      counter: number
      active: number
      limit: number
      duty: number
      max: number
    }
  | undefined
let measuring: Challenge | undefined
function recordOutcome(
  outcome:
    | 'resource_timeout'
    | 'resource_error'
    | 'network_timeout'
    | 'timeout'
    | 'unsupported'
    | 'failed'
    | 'cancelled'
    | 'solved',
  waitMs = Math.round(performance.now() - requestedAt),
) {
  finishStage('wasmMs')
  finishStage('pausedMs')
  finishStage('verifyMs')
  const p = measuring?.parameters
  measuring = undefined
  if (!p?.data.measurement) return
  void fetch('/v1/observations', {
    method: 'POST',
    credentials: 'omit',
    keepalive: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      id: p.data.id,
      method: p.algorithm,
      proof: p.data.measurement,
      device: mobile ? 'mobile' : 'desktop',
      outcome,
      timings,
      tier,
      waitMs: Math.min(3600000, waitMs),
    }),
  }).catch(() => {})
}
function stop() {
  clearTimeout(expiry)
  pausedAt = loadingAt = checkingAt = undefined
  measuring = undefined
  pending = undefined
  job = undefined
  generation++
  worker?.terminate()
  worker = undefined
  request?.abort()
  request = undefined
  clearTimeout(timer)
}
function error(message: string, code = '') {
  recordOutcome(
    code === 'resource_timeout' || code === 'resource_error' || code === 'network_timeout'
      ? code
      : code === 'compute_timeout'
        ? 'timeout'
        : /当前环境|启动计算|当前浏览器/.test(message)
          ? 'unsupported'
          : 'failed',
  )
  if (en)
    message =
      code === 'step_up_required'
        ? 'Additional verification required'
        : code === 'rate_limited'
          ? 'Please try again later'
          : message.includes('超时')
            ? 'Verification timed out'
            : 'Verification could not complete'
  stop()
  show('error', { message, code })
}
function begin() {
  if (button.disabled || phase === 'working' || phase === 'confirm') return
  stop()
  if (!isSecureContext || !crypto.subtle) {
    error('请使用安全连接')
    return
  }
  requestedAt = performance.now()
  timings = { issueMs: 0, wasmMs: 0, pausedMs: 0, verifyMs: 0 }
  show('issuing')
  timer = window.setTimeout(() => error('获取超时，请重试', 'network_timeout'), 13000)
  send('request')
}
async function submit(challenge: Challenge, solution: Solution, seq: number) {
  if (seq !== generation || expired(challenge)) return
  clearTimeout(expiry)
  clearTimeout(timer)
  worker?.terminate()
  checkingAt = performance.now()
  show('solving', { ms: solution.time })
  request = new AbortController()
  timer = window.setTimeout(() => error('服务超时，请重试', 'network_timeout'), 10000)
  try {
    const resp = await fetch('/v1/solutions', {
      method: 'POST',
      signal: request.signal,
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        challenge,
        solution,
        device: matchMedia('(pointer:coarse)').matches ? 'mobile' : 'desktop',
      }),
    })
    const body = await resp.json()
    if (seq !== generation) return
    if (!resp.ok || typeof body.token !== 'string') {
      error(body.message || '校验失败')
      return
    }
    clearTimeout(timer)
    const waitMs = Math.round(performance.now() - requestedAt)
    recordOutcome('solved', waitMs)
    show('solved', { ms: solution.time, waitMs, timings }, body.token)
    timer = window.setTimeout(
      () => {
        stop()
        show('expired')
      },
      Math.max(
        0,
        Number.isFinite(body.ttl) ? body.ttl * 1000 - 500 : body.expires * 1000 - Date.now() - 500,
      ),
    )
  } catch {
    if (seq === generation) error('网络异常，请重试')
  }
}
function stepLimit(p: Challenge['parameters']) {
  const v = Number(p.data.profile ?? 1)
  const max = p.algorithm === 'PBKDF2/SHA-256' ? 2500 : p.algorithm === 'ARGON2ID' ? 625 : 313
  return Math.ceil(max / v)
}
function validProfile(p: Challenge['parameters']) {
  const version = p.data.profile ?? '1'
  const budget = Number(p.data.memoryKiB ?? 2048)
  const steps = Number(p.data.steps ?? stepLimit(p))
  if (
    !['1', '2'].includes(version) ||
    !Number.isInteger(budget) ||
    budget < 1024 ||
    budget > 2048 ||
    !Number.isInteger(steps) ||
    steps < 1 ||
    steps > stepLimit(p)
  )
    return false
  const v = Number(version)
  switch (p.algorithm) {
    case 'PBKDF2/SHA-256':
      return p.cost === 2500 * v && !p.memoryCost && !p.parallelism
    case 'ARGON2ID':
      return p.cost === v && p.memoryCost === 2048 && p.parallelism === 1 && budget >= 2048
    case 'SCRYPT':
      return p.cost === 1024 * v && p.memoryCost === 8 && p.parallelism === 1 && budget >= 1024 * v
    default:
      return false
  }
}
function run(c: Challenge) {
  const p = c?.parameters
  if (
    !p ||
    p.data?.origin !== target ||
    p.data?.site !== site ||
    !validProfile(p) ||
    p.keyLength !== 32 ||
    !/^[a-f0-9]{32}$/.test(p.salt) ||
    !/^[a-f0-9]{32}$/.test(p.nonce) ||
    !/^[a-f0-9]{24}$/.test(p.keyPrefix) ||
    p.nonce?.length > 128 ||
    p.salt?.length > 128
  ) {
    error('挑战与站点不匹配')
    return
  }
  if (expired(c)) return
  clearTimeout(timer)
  if (!measuring) {
    timings.issueMs = Math.round(performance.now() - requestedAt)
    expiry = window.setTimeout(() => {
      if (!document.hidden) expire()
    }, remainingMs(c))
  }
  measuring = c
  if (p.algorithm !== 'PBKDF2/SHA-256' && typeof WebAssembly === 'undefined') {
    error('当前环境不支持 WASM', 'unsupported')
    return
  }
  if (!buttonTrigger && mode === 'managed' && p.data.interaction === 'click' && phase !== 'confirm') {
    pending = c
    show('confirm', { id: p.data.id, algorithm: p.algorithm })
    return
  }
  pending = undefined
  const limit = Math.max(1000, Math.min(5000, Number(p.data.mobileMs) || 4000))
  job = {
    challenge: c,
    counter: 0,
    elapsed: 0,
    active: 0,
    max: Number(p.data.steps ?? stepLimit(p)),
    limit: mobile ? limit : Math.max(1000, Math.min(5000, Number(p.data.desktopMs) || 5000)),
    duty: mobile
      ? Math.max(30, Math.min(p.data.lowPower === 'true' ? 40 : 100, Number(p.data.duty) || 70))
      : 100,
  }
  resume()
}
function resume() {
  const current = job
  if (!current || expired(current.challenge)) return
  if (document.hidden) {
    pausedAt ??= performance.now()
    show('paused')
    return
  }
  if (current.elapsed >= current.limit) {
    error('计算超时，请重试', 'compute_timeout')
    return
  }
  const c = current.challenge,
    p = c.parameters
  finishStage('pausedMs')
  current.active = 0
  show('working', { id: p.data.id, algorithm: p.algorithm })
  const seq = ++generation
  if (p.algorithm !== 'PBKDF2/SHA-256') loadingAt = performance.now()
  const watchdog = () => {
    clearTimeout(timer)
    timer = window.setTimeout(
      () => {
        if (seq !== generation || expired(c)) return
        if (loadingAt !== undefined) error('计算资源加载超时', 'resource_timeout')
        else error('计算线程无响应', 'worker_stalled')
      },
      loadingAt !== undefined ? 8000 : 5000 + ((current.limit - current.elapsed) * 100) / current.duty,
    )
  }
  try {
    worker = new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
    worker.onmessage = ({ data }) => {
      if (seq !== generation || expired(c)) return
      if (data.loaded) {
        finishStage('wasmMs')
        timings.cached = data.cached
        watchdog()
        return
      }
      if (data.error) {
        if (data.error === 'resource') {
          error('计算资源加载失败', 'resource_error')
          return
        }
        if (data.error === 'timeout') error('计算超时，请重试', 'compute_timeout')
        else if (data.error === 'unsupported') error('当前环境无法完成验证', 'unsupported')
        else error('计算未完成', 'failed')
        return
      }
      if (typeof data.progress === 'number') {
        current.active = data.active
        current.counter = data.progress
        return
      }
      const elapsed = data.active + current.elapsed
      if (elapsed > current.limit) {
        error('计算超时，请重试', 'compute_timeout')
        return
      }
      job = undefined
      void submit(c, { counter: data.counter, derivedKey: data.derivedKey, time: Math.round(elapsed) }, seq)
    }
    worker.onerror = () => {
      if (seq === generation) error('当前浏览器无法计算')
    }
    watchdog()
    worker.postMessage({
      params: p,
      counter: current.counter,
      duty: current.duty,
      max: current.max,
      remaining: current.limit - current.elapsed,
    })
  } catch {
    error('无法启动计算线程')
  }
}
function cancel() {
  recordOutcome('cancelled')
  stop()
  show('cancelled')
}
function visibility() {
  if (pending && !document.hidden) {
    expired(pending)
    return
  }
  if (!job) return
  if (document.hidden && phase === 'working') {
    generation++
    worker?.terminate()
    clearTimeout(timer)
    finishStage('wasmMs')
    pausedAt = performance.now()
    job.elapsed += job.active
    show('paused')
  } else if (!document.hidden && phase === 'paused') resume()
}
if (parent !== window && /^https?:\/\/[^/?#]+$/.test(target)) {
  window.addEventListener('message', (e) => {
    if (e.source !== parent || e.origin !== target || e.data?.channel !== 'pc/1') return
    switch (e.data.kind) {
      case 'challenge':
        if (phase === 'issuing') run(e.data.challenge)
        break
      case 'failure':
        if (phase === 'issuing') error(String(e.data.message).slice(0, 72), String(e.data.code || ''))
        break
      case 'cancel':
        cancel()
        break
      case 'reset':
        stop()
        show('ready')
        break
      case 'execute':
        begin()
        break
    }
  })
  button.onclick = () =>
    phase === 'working' ? cancel() : pending && phase === 'confirm' ? run(pending) : begin()
  document.addEventListener('visibilitychange', visibility)
  window.addEventListener('pagehide', stop)
  void loadAppearance().then(({ mode: resolvedMode, size }) => {
    if (params.get('size') === 'site' && size) send('size', { size })
    send('ready', { mode: resolvedMode })
    show('ready')
  })
} else {
  button.disabled = true
  root.querySelector('b')!.textContent = '需要从接入页面使用'
}
