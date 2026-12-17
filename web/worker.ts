import type { Challenge } from './protocol'
declare const __KDF_URL__: string
type Params = Challenge['parameters']
const unhex = (s: string) => Uint8Array.from(s.match(/../g) || [], (v) => parseInt(v, 16))
const hex = (a: Uint8Array) => Array.from(a, (v) => v.toString(16).padStart(2, '0')).join('')
const sleep = (ms: number) => new Promise<void>((ok) => setTimeout(ok, ms))
type Kdf = {
  memory: WebAssembly.Memory
  io_ptr(): number
  derive(method: number, n: number, s: number, counter: number): number
}
async function makeKdf(p: Params) {
  const salt = unhex(p.salt),
    nonce = unhex(p.nonce)
  if (p.algorithm === 'PBKDF2/SHA-256') {
    const pwd = new Uint8Array(nonce.length + 4)
    pwd.set(nonce)
    const view = new DataView(pwd.buffer)
    return async (counter: number) => {
      view.setUint32(nonce.length, counter, false)
      const key = await crypto.subtle.importKey('raw', pwd, 'PBKDF2', false, ['deriveBits'])
      return new Uint8Array(
        await crypto.subtle.deriveBits(
          { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: p.cost },
          key,
          256,
        ),
      )
    }
  }
  const response = await fetch(__KDF_URL__, { credentials: 'omit' })
  if (!response.ok) throw new Error('WASM')
  const bytes = await response.arrayBuffer()
  const { instance } = await WebAssembly.instantiate(bytes)
  const entry = performance.getEntriesByType('resource').find((v) => v.name === response.url) as
    PerformanceResourceTiming | undefined
  self.postMessage({ loaded: true, cached: entry ? entry.transferSize === 0 : undefined })
  const wasm = instance.exports as unknown as Kdf
  const offset = wasm.io_ptr()
  const input = new Uint8Array(wasm.memory.buffer, offset, 128)
  input.set(nonce)
  input.set(salt, 64)
  const method = (p.algorithm === 'ARGON2ID' ? 1 : 2) + (p.data.profile === '2' ? 2 : 0)
  return (counter: number) => {
    if (!wasm.derive(method, nonce.length, salt.length, counter)) throw new Error('KDF')
    // The first call can grow the linear memory, which invalidates old views.
    return new Uint8Array(wasm.memory.buffer, offset + 128, 32)
  }
}
self.onmessage = async ({
  data,
}: {
  data: { params: Params; counter: number; duty: number; remaining: number; max: number }
}) => {
  let loading = data.params.algorithm !== 'PBKDF2/SHA-256'
  try {
    const p = data.params,
      prefix = unhex(p.keyPrefix)
    const derive = await makeKdf(p)
    loading = false
    const duty = Math.max(0.3, Math.min(1, data.duty / 100))
    let active = 0,
      slice = 0
    for (let counter = data.counter; counter < data.max; counter++) {
      const start = performance.now()
      const d = await derive(counter)
      const duration = performance.now() - start
      active += duration
      slice += duration
      if (active > data.remaining) {
        self.postMessage({ error: 'timeout' })
        return
      }
      if (prefix.every((v, i) => v === d[i])) {
        self.postMessage({ counter, derivedKey: hex(d), active })
        return
      }
      if (slice >= (duty <= 0.4 ? 6 : 12)) {
        self.postMessage({ progress: counter + 1, active })
        if (duty < 1) await sleep(slice * (1 / duty - 1))
        slice = 0
      }
    }
    self.postMessage({ error: 'unsolved' })
  } catch (err) {
    self.postMessage({
      error:
        typeof WebAssembly === 'undefined' ||
        err instanceof DOMException ||
        err instanceof WebAssembly.CompileError
          ? 'unsupported'
          : loading
            ? 'resource'
            : 'failed',
    })
  }
}
