import type { Challenge, Phase, Solution } from './protocol'
import './frame.css'

const params = new URLSearchParams(location.search)
const target = params.get('parent') || ''
const site = params.get('site')
const root = document.querySelector<HTMLElement>('#app')!
const theme = params.get('theme')
if (theme === 'dark' || (theme === 'auto' && matchMedia('(prefers-color-scheme:dark)').matches))
  document.documentElement.classList.add('dark')
root.innerHTML = `<button type="button" class="widget"><span class="selector"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2.6"><path d="m5 12 4 4 10-10"/></svg></span><span class="caption" aria-live="polite"><b></b><small></small></span><span class="emblem"><img src="/mark.svg" alt=""/><strong>PowCaptcha</strong></span></button>`
const button = root.querySelector('button')!
const labels: Record<Phase, [string, string]> = {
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
  details: { message?: string; ms?: number; id?: string; algorithm?: string } = {},
  token?: string,
) {
  phase = next
  button.dataset.state = next
  button.disabled = ['solving', 'solved', 'issuing', 'paused'].includes(next)
  root.querySelector('b')!.textContent = labels[next][0]
  const small = root.querySelector('small')!
  small.textContent = details.message || labels[next][1]
  small.title = small.textContent
  if (target && parent !== window) send('state', { update: { phase, ...details }, token })
}
const mobile = matchMedia('(pointer:coarse)').matches
let job:
  | { challenge: Challenge; elapsed: number; counter: number; started: number; limit: number; duty: number }
  | undefined
function stop() {
  job = undefined
  generation++
  worker?.terminate()
  worker = undefined
  request?.abort()
  request = undefined
  clearTimeout(timer)
}
function error(message: string) {
  stop()
  show('error', { message })
}
function begin() {
  if (button.disabled || phase === 'working') return
  stop()
  if (!isSecureContext || !crypto.subtle) {
    error('请使用安全连接')
    return
  }
  show('issuing')
  timer = window.setTimeout(() => error('获取超时，请重试'), 13000)
  send('request')
}
async function submit(challenge: Challenge, solution: Solution, seq: number) {
  clearTimeout(timer)
  worker?.terminate()
  show('solving', { ms: solution.time })
  request = new AbortController()
  timer = window.setTimeout(() => error('服务超时，请重试'), 10000)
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
    show('solved', { ms: solution.time }, body.token)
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
function validProfile(p: Challenge['parameters']) {
  switch (p.algorithm) {
    case 'PBKDF2/SHA-256':
      return p.cost === 2500 && !p.memoryCost && !p.parallelism
    case 'ARGON2ID':
      return p.cost === 1 && p.memoryCost === 2048 && p.parallelism === 1
    case 'SCRYPT':
      return p.cost === 1024 && p.memoryCost === 8 && p.parallelism === 1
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
  clearTimeout(timer)
  const limit = Math.max(1000, Math.min(5000, Number(p.data.mobileMs) || 4000))
  job = {
    challenge: c,
    counter: 0,
    elapsed: 0,
    started: 0,
    limit: mobile ? limit : 5000,
    duty: mobile ? Number(p.data.duty) || 70 : 100,
  }
  resume()
}
function resume() {
  const current = job
  if (!current) return
  if (document.hidden) {
    show('paused')
    return
  }
  if (current.elapsed >= current.limit) {
    error('计算超时，请重试')
    return
  }
  const c = current.challenge,
    p = c.parameters
  current.started = performance.now()
  show('working', { id: p.data.id, algorithm: p.algorithm })
  const seq = ++generation
  try {
    worker = new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
    worker.onmessage = ({ data }) => {
      if (seq !== generation) return
      if (data.error) {
        error('当前环境无法完成验证')
        return
      }
      if (typeof data.progress === 'number') {
        current.counter = data.progress
        return
      }
      const elapsed = performance.now() - current.started + current.elapsed
      if (elapsed > current.limit) {
        error('计算超时，请重试')
        return
      }
      job = undefined
      void submit(c, { ...data, time: Math.round(elapsed) }, seq)
    }
    worker.onerror = () => {
      if (seq === generation) error('当前浏览器无法计算')
    }
    timer = window.setTimeout(() => error('计算超时，请重试'), current.limit - current.elapsed)
    worker.postMessage({ params: p, counter: current.counter, duty: current.duty })
  } catch {
    error('无法启动计算线程')
  }
}
function cancel() {
  stop()
  show('cancelled')
}
function visibility() {
  if (!job) return
  if (document.hidden && phase === 'working') {
    generation++
    worker?.terminate()
    clearTimeout(timer)
    job.elapsed += performance.now() - job.started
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
        if (phase === 'issuing') error(String(e.data.message).slice(0, 72))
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
  button.onclick = () => (phase === 'working' ? cancel() : begin())
  document.addEventListener('visibilitychange', visibility)
  window.addEventListener('pagehide', stop)
  show('ready')
  send('ready')
} else {
  button.disabled = true
  root.querySelector('b')!.textContent = '需要从接入页面使用'
}
