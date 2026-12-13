import type { Challenge } from './protocol'
const unhex = (s: string) => Uint8Array.from(s.match(/../g) || [], (v) => parseInt(v, 16))
const hex = (a: Uint8Array) => Array.from(a, (v) => v.toString(16).padStart(2, '0')).join('')
// ALTCHA v2 CounterModeUint32: the counter is appended to the nonce, big endian.
self.onmessage = async ({ data }: { data: Challenge['parameters'] }) => {
  try {
    const start = performance.now()
    const salt = unhex(data.salt),
      nonce = unhex(data.nonce)
    const pwd = new Uint8Array(nonce.length + 4)
    pwd.set(nonce)
    const view = new DataView(pwd.buffer)
    const prefix = unhex(data.keyPrefix)
    for (let counter = 0; counter < 2500; counter++) {
      view.setUint32(nonce.length, counter, false)
      const key = await crypto.subtle.importKey('raw', pwd, 'PBKDF2', false, ['deriveBits'])
      const buf = await crypto.subtle.deriveBits(
        { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: data.cost },
        key,
        256,
      )
      const d = new Uint8Array(buf)
      if (prefix.every((v, i) => v === d[i])) {
        self.postMessage({ counter, derivedKey: hex(d), time: Math.round(performance.now() - start) })
        return
      }
      if (performance.now() - start > 5000) break
    }
    self.postMessage({ error: '计算超时，请重试' })
  } catch {
    self.postMessage({ error: '当前环境不支持安全计算' })
  }
}
