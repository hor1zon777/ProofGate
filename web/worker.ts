import type { Challenge } from './protocol'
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
          { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: 2500 },
          key,
          256,
        ),
      )
    }
  }
  const response = await fetch('/pow-kdf.wasm', { credentials: 'omit' })
  if (!response.ok) throw new Error('WASM')
  const { instance } = await WebAssembly.instantiate(await response.arrayBuffer())
  const wasm = instance.exports as unknown as Kdf
  const offset = wasm.io_ptr()
  const input = new Uint8Array(wasm.memory.buffer, offset, 128)
  input.set(nonce)
  input.set(salt, 64)
  const method = p.algorithm === 'ARGON2ID' ? 1 : 2
  return (counter: number) => {
    if (!wasm.derive(method, nonce.length, salt.length, counter)) throw new Error('KDF')
    // The first call can grow the linear memory, which invalidates old views.
    return new Uint8Array(wasm.memory.buffer, offset + 128, 32)
  }
}
self.onmessage = async ({ data }: { data: { params: Params; counter: number; duty: number } }) => {
  try {
    const p = data.params,
      prefix = unhex(p.keyPrefix)
    const derive = await makeKdf(p)
    const duty = Math.max(0.3, Math.min(1, data.duty / 100))
    let since = performance.now()
    const max = p.algorithm === 'PBKDF2/SHA-256' ? 2500 : p.algorithm === 'ARGON2ID' ? 625 : 313
    for (let counter = data.counter; counter < max; counter++) {
      const d = await derive(counter)
      if (prefix.every((v, i) => v === d[i])) {
        self.postMessage({ counter, derivedKey: hex(d) })
        return
      }
      const active = performance.now() - since
      if (active >= 12) {
        self.postMessage({ progress: counter + 1 })
        if (duty < 1) await sleep(active * (1 / duty - 1))
        since = performance.now()
      }
    }
    self.postMessage({ error: 'unsolved' })
  } catch {
    self.postMessage({ error: 'unsupported' })
  }
}
