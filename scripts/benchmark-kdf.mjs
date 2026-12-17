// Local, single-worker primitive measurements; no service, traffic or real challenges.
import { readFileSync } from 'node:fs'
import { performance } from 'node:perf_hooks'
import { webcrypto } from 'node:crypto'
const bytes = readFileSync('web/public/pow-kdf.wasm')
for (const version of [1, 2])
  for (const method of [0, 1, 2]) {
    const {
      instance: { exports: wasm },
    } = await WebAssembly.instantiate(bytes)
    const pwd = new Uint8Array(20),
      salt = new Uint8Array(16),
      view = new DataView(pwd.buffer)
    const samples = []
    for (let i = 0; i < 105; i++) {
      const start = performance.now()
      if (method === 0) {
        view.setUint32(16, i, false)
        const key = await webcrypto.subtle.importKey('raw', pwd, 'PBKDF2', false, ['deriveBits'])
        await webcrypto.subtle.deriveBits(
          { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: 2500 * version },
          key,
          256,
        )
      } else if (!wasm.derive(method + 2 * (version - 1), 16, 16, i)) {
        throw Error('derivation failed')
      }
      if (i >= 5) samples.push(performance.now() - start)
    }
    if (method) {
      if (wasm.memory.buffer.byteLength > 4194304) throw Error('WASM cap exceeded')
      let blocked = false
      try {
        wasm.memory.grow(65 - wasm.memory.buffer.byteLength / 65536)
      } catch (e) {
        blocked = e instanceof RangeError
      }
      if (!blocked) throw Error('WASM memory limit missing')
    }
    samples.sort((a, b) => a - b)
    const name = ['PBKDF2/WebCrypto', 'Argon2id/WASM', 'Scrypt/WASM'][method]
    console.log(
      name + ' v' + version,
      'P50',
      samples[49].toFixed(3),
      'ms; P95',
      samples[94].toFixed(3),
      'ms; wasm KiB',
      method ? wasm.memory.buffer.byteLength / 1024 : 'n/a',
    )
  }
