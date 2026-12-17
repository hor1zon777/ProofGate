// Exercise a real previous release entirely in an isolated temporary directory.
import { chromium } from '@playwright/test'
import { spawn } from 'node:child_process'
import { createServer } from 'node:net'
import { randomBytes, createHmac } from 'node:crypto'
import { mkdtemp, realpath, rm, mkdir } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { once } from 'node:events'
import assert from 'node:assert/strict'
const [previous, next] = process.argv.slice(2)
if (!previous || !next) throw new Error('node tests/upgrade.mjs <previous-executable> <new-executable>')
const location = resolve('artifacts', 'upgrade')
await mkdir(location, { recursive: true })
const root = await realpath(location)
const temp = await mkdtemp(join(root, 'fixture-'))
const port = createServer()
port.listen(0, '127.0.0.1')
await once(port, 'listening')
const addr = '127.0.0.1:' + port.address().port
const origin = 'http://' + addr.replace('127.0.0.1', 'localhost')
await new Promise((resolve) => port.close(resolve))
let server, browser
async function start(binary) {
  server = spawn(
    resolve(binary),
    ['-addr', addr, '-data', temp, '-origin', origin, '-admin-origin', origin],
    {
      windowsHide: true,
      stdio: ['ignore', 'pipe', 'pipe'],
    },
  )
  let text = ''
  return new Promise((done, fail) => {
    server.on('error', fail)
    server.on('exit', (code) => fail(new Error('server stopped ' + code)))
    server.stderr.on('data', (data) => process.stderr.write(data))
    server.stdout.on('data', (data) => {
      text += data
      const match = text.match(/http:\/\/[^\s]+#invite=[\w-]{43}/)
      if (match) done(match[0])
      else if (text.includes('完成初始化')) done('')
      else if (text.includes(origin + '/admin') && !text.includes('#invite=')) done('')
    })
  })
}
async function stop() {
  if (server && server.exitCode === null && server.signalCode === null) {
    const exit = once(server, 'exit')
    server.kill()
    await exit
  }
}
function code(secret, offset) {
  const bits = [...secret]
    .map((ch) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(ch).toString(2).padStart(5, '0'))
    .join('')
  const msg = Buffer.alloc(8)
  msg.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + offset))
  const h = createHmac('sha1', Buffer.from(bits.match(/[01]{8}/g).map((s) => parseInt(s, 2))))
    .update(msg)
    .digest()
  return String((h.readUInt32BE(h.at(-1) & 15) & 0x7fffffff) % 1000000).padStart(6, '0')
}
try {
  const link = await start(previous)
  const chrome = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe'
  const executablePath =
    process.env.CHROME_PATH ||
    (!existsSync(chromium.executablePath()) && existsSync(chrome) ? chrome : undefined)
  browser = await chromium.launch({ executablePath })
  const context = await browser.newContext({ locale: 'zh-CN' })
  const page = await context.newPage()
  page.setDefaultTimeout(10000)
  const get = async (path) => {
    const resp = await context.request.get(origin + '/api/' + path)
    assert.equal(resp.status(), 200, path)
    return resp.json()
  }
  const post = async (path, data) => {
    const resp = await context.request.post(origin + '/api/' + path, {
      headers: { Origin: origin, 'X-Pow-Request': '1' },
      data,
    })
    assert.equal(resp.status(), 200, path)
    return resp.json()
  }
  const pwd = randomBytes(24).toString('hex')
  const setup = link ? { token: link.split('#invite=')[1] } : { origin, name: 'admin' }
  const { secret, token } = await post(link ? 'enroll' : 'setup/enroll', setup)
  await post(link ? 'register' : 'setup', {
    ...setup,
    ...(token ? { token } : {}),
    password: pwd,
    code: code(secret, -1),
  })
  await page.goto(origin)
  await page.getByText('自动验证', { exact: true }).click()
  await page.getByText('再试一次', { exact: true }).waitFor()
  const created = await post('sites', {
    name: 'Legacy integration',
    origins: ['https://portal.example'],
    actions: ['login'],
  })
  // v1.9+ can contain a legacy invoice predating the correction ledger.
  const op = randomBytes(18).toString('base64url')
  const original = randomBytes(18).toString('base64url')
  const business = async (path, payload) =>
    context.request.post(origin + '/v1/' + path, {
      headers: { Authorization: 'Bearer ' + created.secret },
      data: { site: created.site.id, operation: op, ...payload },
    })
  const supportsCosts =
    'templates' in (await get('sites')) &&
    (await context.request.get(origin + '/api/analysis?section=experiments&site=local_demo')).ok()
  if (supportsCosts) {
    assert.equal(
      (
        await business('challenges', {
          origin: 'https://portal.example',
          action: 'login',
          session: randomBytes(16).toString('hex'),
          subject: randomBytes(16).toString('hex'),
          remoteIp: '192.0.2.5',
        })
      ).status(),
      200,
    )
    assert.equal(
      (
        await business('feedback', {
          event: original,
          kind: 'cost',
          computeMicros: 300,
          smsMicros: 0,
          otherMicros: 0,
        })
      ).status(),
      200,
    )
  }
  await post('backups', { note: 'previous release' })
  await page.waitForURL(origin + '/')
  const until = Date.now() + 10000
  let list
  do {
    list = await get('backups')
    if (list.job.status === 'success') break
    await page.waitForTimeout(100)
  } while (Date.now() < until)
  assert.equal(list.job.status, 'success')
  const archive = list.items[0].id
  await stop()
  assert.equal(await start(next), '')
  const sites = await get('sites')
  assert.ok(sites.sites.some((v) => v.id === created.site.id && v.active))
  const old = await get('dashboard?site=local_demo')
  assert.equal(old.counts.verified, 1)
  assert.equal(
    old.points.reduce((sum, item) => sum + item.issued, 0),
    1,
  )
  await page.reload()
  await page.getByText('自动验证', { exact: true }).click()
  await page.getByText('再试一次', { exact: true }).waitFor()
  const current = await get('dashboard?site=local_demo')
  assert.equal(current.counts.verified, 2)
  assert.equal(
    current.points.reduce((sum, item) => sum + item.issued, 0),
    2,
  )
  const devices = await get('analysis?section=devices&site=local_demo')
  assert.equal(devices.total[0].solved, 2)
  assert.equal(
    devices.profile.reduce((sum, v) => sum + v.total, 0),
    2,
  )
  assert.ok(devices.profile.some((v) => v.name === 'PBKDF2/SHA-256 v1' && v.solved >= 1))
  const recovery = await post('security/codes', { code: code(secret, 0) })
  const cdp = await context.newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
  const ceremony = await post('security/passkeys/start', { code: recovery.codes[0] })
  const credential = await page.evaluate(
    async (options) =>
      (
        await navigator.credentials.create({
          publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options),
        })
      ).toJSON(),
    ceremony.options.publicKey,
  )
  await post('security/passkeys/finish/' + ceremony.id + '?label=upgraded', credential)
  assert.equal((await get('security')).keys.length, 1)
  const siteKeyPath = 'sites/' + created.site.id + '/key'
  const before = await get('keys?site=' + created.site.id)
  assert.equal(before[0].status, 'active')
  if (supportsCosts) {
    assert.equal(
      (
        await business('feedback', {
          event: randomBytes(18).toString('hex'),
          kind: 'adjust',
          previous: original,
          computeMicros: 250,
          smsMicros: 0,
          otherMicros: 0,
        })
      ).status(),
      200,
    )
    const bill = await post('reconciliation', { site: created.site.id, operation: op })
    assert.deepEqual(
      bill.history.map((v) => v.compute),
      [300, 250],
    )
  }
  await post(siteKeyPath, { code: recovery.codes[2], revoke: true })
  await post('keys', { purpose: 'archive', code: recovery.codes[3] })
  await post('keys', { purpose: 'field', code: recovery.codes[4] })
  const preview = await post('backups/' + archive + '/preview', {})
  assert.equal(preview.instance, list.instance)
  assert.equal(preview.changes.length, 2)
  await post('backups/' + archive + '/restore', {
    preview: preview.preview,
    expires: preview.expires,
    confirm: archive,
    code: recovery.codes[1],
  })
  const timeout = Date.now() + 20000
  let state
  do {
    state = await get('session')
    if (!state.maintenance && !state.user) break
    await page.waitForTimeout(100)
  } while (Date.now() < timeout)
  assert.equal(state.user, null)
  await post('login', { name: 'admin', password: pwd, code: code(secret, 1) })
  const security = await get('security')
  assert.equal(security.remaining, 5)
  assert.equal(security.keys[0].label, 'upgraded')
  assert.ok((await get('backups')).items.some((i) => i.kind === 'safety'))
  assert.ok((await get('sites')).sites.some((i) => i.id === created.site.id && !i.active))
  assert.equal((await get('keys?site=' + created.site.id))[0].status, 'revoked')
  assert.ok(
    (await get('keys')).some((v) => v.purpose === 'archive' && v.status === 'active' && v.version === 2),
  )
  const checked = await post('protection/check', {})
  assert.equal(checked.check.audit, true)
  assert.equal(checked.check.database, true)
  assert.equal((await get('analysis?section=business&site=local_demo')).items[0].completed, 1)
  if (supportsCosts) {
    const bill = await post('reconciliation', { site: created.site.id, operation: op })
    assert.deepEqual(
      bill.history.map((v) => v.compute),
      [300],
    )
  }
  const legacy = await get('analysis?section=experiments&site=local_demo')
  assert.equal(legacy.items[0].costSamples, 0)
  assert.equal(legacy.items[0].computePerThousand, null)
  assert.equal(legacy.items[0].insufficient, true)
  console.log(
    'PASS previous release -> new release with existing users, sites and metrics; legacy archive preview, rekey, full restore, revocation, audit and new login',
  )
} finally {
  await browser?.close()
  await stop()
  if ((await realpath(temp)) === temp && temp.startsWith(join(root, 'fixture-')))
    await rm(temp, { recursive: true, force: true, maxRetries: 3 })
}
