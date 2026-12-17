// A complete local issue -> browser worker -> ticket -> business verification run.
// Uses a disposable database and never exports cookies, tokens or operation IDs.
import { chromium, firefox, webkit } from '@playwright/test'
import { spawn } from 'node:child_process'
import { createServer } from 'node:net'
import { createHmac, randomBytes } from 'node:crypto'
import { mkdir, mkdtemp, realpath, rm, writeFile } from 'node:fs/promises'
import { join, resolve } from 'node:path'
import { once } from 'node:events'
import assert from 'node:assert/strict'
import os from 'node:os'
import { example } from '../examples/site.mjs'
const work = Number(process.env.POW_WORK || 450)
assert(Number.isInteger(work) && work >= 100 && work <= 2500)
const samples = Number(process.env.POW_SAMPLES || 20)
assert(Number.isInteger(samples) && samples >= 1 && samples <= 20)
const folder = resolve('artifacts', 'performance', Date.now() + '-' + randomBytes(4).toString('hex'))
await mkdir(folder, { recursive: true })
const root = await realpath(folder)
console.log('Results:', root)
const targets = process.argv.slice(2)
for (const target of targets.length ? targets : ['chromium']) {
  const [engine, mode = 'desktop'] = target.split(':')
  assert(['chrome', 'msedge', 'firefox', 'webkit', 'chromium'].includes(engine))
  assert(['desktop', 'touch', 'limited', 'power'].includes(mode))
  const batches = Number(process.env.POW_BATCHES || 1)
  assert(Number.isInteger(batches) && batches > 0 && batches <= 20)
  for (let i = 0; i < batches; i++) await measure(engine, mode, i)
}
function totp(enrollment, offset = 0) {
  const bits = [...enrollment]
    .map((v) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(v).toString(2).padStart(5, '0'))
    .join('')
  const key = Buffer.from(bits.match(/[01]{8}/g).map((v) => parseInt(v, 2)))
  const n = Buffer.alloc(8)
  n.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + offset))
  const mac = createHmac('sha1', key).update(n).digest(),
    i = mac.at(-1) & 15
  return String((mac.readUInt32BE(i) & 0x7fffffff) % 1000000).padStart(6, '0')
}

function percentiles(samples) {
  const values = samples.slice().sort((a, b) => a - b)
  const p = (q) => values[Math.ceil(values.length * q) - 1] ?? null
  return { n: values.length, p50: p(0.5), p95: p(0.95) }
}
async function measure(engine, mode, batch) {
  const temp = await mkdtemp(join(root, 'test-'))
  async function port() {
    const tcp = createServer()
    tcp.listen(0, '127.0.0.1')
    await once(tcp, 'listening')
    const p = tcp.address().port
    await new Promise((done) => tcp.close(done))
    return p
  }
  const address = '127.0.0.1:' + (await port()),
    origin = 'http://' + address.replace('127.0.0.1', 'localhost')
  const program = resolve(
    process.env.POW_BINARY ||
      'artifacts/browser-bin/proofgate' + (process.platform === 'win32' ? '.exe' : ''),
  )
  const child = spawn(program, ['-addr', address, '-data', join(temp, 'data')], {
    windowsHide: true,
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  child.stderr.on('data', (b) => process.stderr.write(b))
  let line = ''
  await new Promise((ok, bad) => {
    child.on('error', bad)
    child.stdout.on('data', (buf) => {
      line += buf
      if (line.includes('ProofGate  |')) ok()
    })
    child.on('exit', (code) => bad(Error('Test server exited: ' + code)))
  })

  let browser, local
  try {
    const type = { firefox, webkit }[engine] ?? chromium
    browser = await type.launch(['chrome', 'msedge'].includes(engine) ? { channel: engine } : {})
    const ctx = await browser.newContext({
      hasTouch: mode !== 'desktop',
      viewport: mode === 'desktop' ? { width: 1280, height: 900 } : { width: 390, height: 844 },
    })
    const post = async (route, data) => {
      const response = await ctx.request.post(origin + '/api/' + route, {
        headers: { Origin: origin, 'X-Pow-Request': '1' },
        data,
      })
      assert.equal(response.status(), 200, route)
      return response.json()
    }
    const setup = { name: 'admin', origin }
    const { secret, token } = await post('setup/enroll', setup)
    await post('setup', {
      ...setup,
      token,
      code: totp(secret, -1),
      password: randomBytes(24).toString('hex'),
    })
    const { codes } = await post('security/codes', { code: totp(secret) })
    const host = 'http://127.0.0.1:' + (await port())
    const created = await post('sites', { name: 'performance', origins: [host], actions: ['contact'] })
    let site = created.site
    local = example({ origin: host, site: site.id, secret: created.secret, service: origin })
    local.listen(Number(new URL(host).port), '127.0.0.1')
    await once(local, 'listening')
    const page = await ctx.newPage()
    const result = {
      cpu: os.cpus()[0].model,
      ramMiB: Math.round(os.totalmem() / 1048576),
      os: os.version(),
      engine,
      version: browser.version(),
      mode,
      concurrency: 1,
      start: new Date().toISOString(),
      rows: [],
    }
    if (mode === 'limited') {
      const cdp = await ctx.newCDPSession(page)
      await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 })
      await ctx.addInitScript(() => Object.defineProperty(navigator, 'deviceMemory', { value: 2 }))
    }
    await page.goto(host)
    await page.evaluate(() => widget.destroy())
    for (const algorithmVersion of mode === 'desktop' ? [1, 2] : [1]) {
      for (const algorithm of ['pbkdf2', 'argon2id', 'scrypt']) {
        const policy = {
          ...site.policy,
          algorithmVersion,
          algorithm,
          work,
          cost: 20, // regular tier: no 75% reduction, no boost
          perSession: 100000,
          perIp: 100000,
          lowPower: mode === 'power',
        }
        site = await post('sites/' + site.id, { ...site, policy, code: codes.pop() })
        const start = new Date().toISOString()
        const runs = await page.evaluate(
          async ({ site, samples, expectedSteps }) => {
            const results = []
            for (let i = 0; i < samples; i++) {
              const record = await new Promise((resolve) => {
                const timer = setTimeout(() => finish({ outcome: 'unreported' }), 25000)
                let details = {}
                const finish = (result) => {
                  clearTimeout(timer)
                  test.destroy()
                  resolve({ ...details, ...result })
                }
                const test = window.ProofGate.render('#pow', {
                  site,
                  challenge: async (signal) => {
                    const resp = await fetch('/captcha/challenge', {
                      signal,
                      method: 'POST',
                      headers: { 'Content-Type': 'application/json' },
                      body: '{}',
                    })
                    const c = await resp.json()
                    if (!resp.ok || Number(c.parameters.data.steps) !== expectedSteps)
                      throw Error('Unexpected challenge profile')
                    details.steps = Number(c.parameters.data.steps)
                    return c
                  },
                  mode: 'auto',
                  onState(state) {
                    if (state.phase === 'solved')
                      Object.assign(details, { compute: state.ms, wait: state.waitMs, ...state.timings })
                    if (state.phase === 'error') finish({ outcome: state.code || 'failed' })
                  },
                  async onSuccess(token) {
                    try {
                      const resp = await fetch('/submit', {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ token }),
                      })
                      finish({ ...details, outcome: resp.ok ? 'solved' : 'verify_failed' })
                    } catch {
                      finish({ outcome: 'failed' })
                    }
                  },
                })
              })
              results.push(record)
            }
            return results
          },
          {
            site: site.id,
            samples,
            expectedSteps: Math.ceil(
              work / ({ pbkdf2: 1, argon2id: 4, scrypt: 8 }[algorithm] * algorithmVersion),
            ),
          },
        )
        const ok = runs.filter((r) => r.outcome === 'solved')
        const row = {
          start,
          end: new Date().toISOString(),
          algorithm,
          algorithmVersion,
          work,
          steps: Math.ceil(work / ({ pbkdf2: 1, argon2id: 4, scrypt: 8 }[algorithm] * algorithmVersion)),
          samples,
          runs,
          counts: {},
          active: percentiles(ok.map((r) => r.compute)),
          waiting: percentiles(ok.map((r) => r.wait)),
        }
        for (const r of runs) row.counts[r.outcome] = (row.counts[r.outcome] || 0) + 1
        result.rows.push(row)
        console.log(
          engine,
          mode,
          algorithm,
          algorithmVersion,
          ok.length + '/' + samples,
          row.active.p95,
          row.waiting.p95,
        )
      }
    }
    result.end = new Date().toISOString()
    await writeFile(
      join(
        root,
        engine + '-' + mode + '-batch' + batch + '-regular' + (work === 450 ? '' : '-' + work) + '.json',
      ),
      JSON.stringify(result, null, 2) + '\n',
    )
    assert(
      result.rows.every((v) => v.counts.solved === samples),
      'one or more failed samples, see report',
    )
  } finally {
    await browser?.close()
    local?.close()
    if (child.exitCode === null && child.signalCode === null) {
      const done = once(child, 'exit')
      child.kill()
      await done
    }
    if ((await realpath(temp)) === temp && temp.startsWith(join(root, 'test-')))
      await rm(temp, { recursive: true, force: true, maxRetries: 3 })
  }
}
