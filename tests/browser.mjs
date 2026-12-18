import { build } from 'vite'
import vue from '@vitejs/plugin-vue'
import { chromium } from '@playwright/test'
import { spawn } from 'node:child_process'
import { createServer } from 'node:net'
import { createHash, createHmac, randomBytes } from 'node:crypto'
import { mkdtemp, mkdir, rm, realpath } from 'node:fs/promises'
import { existsSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { once } from 'node:events'
import assert from 'node:assert/strict'
import { example } from '../examples/site.mjs'

const releaseVersion = readFileSync('web/version.ts', 'utf8').match(/VERSION = '([^']+)'/)[1]
const folder = resolve('artifacts', 'browser')
await mkdir(folder, { recursive: true })
const root = await realpath(folder)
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
const windowsChrome = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe'
const channel =
  process.env.CHROME_PATH ||
  (!existsSync(chromium.executablePath()) && existsSync(windowsChrome) ? windowsChrome : undefined)
let browser, local, screen
const errors = []
// This test acts as the authenticator for a fresh disposable test database.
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
try {
  browser = await chromium.launch({ executablePath: channel, headless: true })
  const context = await browser.newContext({
    viewport: { width: 1440, height: 960 },
    locale: 'zh-CN',
    timezoneId: 'Asia/Shanghai',
    reducedMotion: 'reduce',
  })
  const page = (screen = await context.newPage())
  page.setDefaultTimeout(9000)
  page.on('pageerror', (e) => errors.push(e.message))
  let unloadDecision
  page.on('dialog', async (d) => {
    if (d.type() === 'beforeunload' && unloadDecision) {
      const decision = unloadDecision
      unloadDecision = undefined
      await d[decision]()
      return
    }
    errors.push('Unexpected browser dialog: ' + d.type())
    await d.dismiss()
  })
  let expectPinFailure = false
  let expectDeniedLogin = false
  let expectInvalidOTP = false
  let interrupted = false
  page.on('console', (msg) => {
    if (interrupted && msg.location().url === origin + '/api/updates' && msg.text().includes('503')) return
    if (
      expectInvalidOTP &&
      ['codes', 'settings'].some((action) => msg.location().url === origin + '/api/security/' + action) &&
      msg.text().includes('400')
    )
      return
    if (expectPinFailure && msg.location().url.endsWith('/pin') && msg.text().includes('409')) return
    if (expectDeniedLogin && msg.location().url === origin + '/api/login' && msg.text().includes('401'))
      return
    if (msg.type() === 'error') errors.push(msg.text().slice(0, 200))
  })
  const button = (name) => page.getByRole('button', { name, exact: true })
  const click = async (name) => button(name).click()
  const text = async (s) => page.getByText(s, { exact: true }).first().waitFor({ state: 'visible' })
  const nav = async (s) => page.locator('aside nav').getByText(s, { exact: true }).click()
  const mobile = () => page.setViewportSize({ width: 390, height: 844 })
  const desktop = () => page.setViewportSize({ width: 1440, height: 960 })
  async function snap(name) {
    if (page.url().startsWith(origin + '/admin')) {
      const badge = page.locator('.version-badge')
      await badge.waitFor({ state: 'attached' })
      assert.equal(await badge.textContent(), releaseVersion)
      if (await page.locator('.console').count()) {
        assert.equal(await page.locator('.topbar .version-badge').count(), 0)
        assert.equal(await page.locator('aside .version-badge').count(), 1)
      }
    }
    await page.waitForTimeout(200)
    await page.screenshot({ path: join(root, name + '.png'), fullPage: true, animations: 'disabled' })
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)
    assert.ok(overflow <= 1, name + ' overflows by ' + overflow + 'px')
  }
  await page.goto(origin)
  await text('初始化控制台')
  const setupStep = page.locator('.setup-steps [aria-current=step]')
  assert.match(await setupStep.innerText(), /访问配置/)
  await snap('initial')
  await mobile()
  await snap('initial-mobile')
  const proxies = page.getByLabel('可信代理或 CDN 网段', { exact: false })
  const ipHeader = page.getByLabel('客户端 IP 请求头', { exact: false })
  assert.equal(await ipHeader.count(), 0)
  await proxies.fill('192.0.2.0/24, 2001:db8::/32')
  await ipHeader.fill('CF-Connecting-IP')
  assert.ok(
    (await page.locator('#ip-headers option').evaluateAll((items) => items.map((el) => el.value))).includes(
      'X-Forwarded-For',
    ),
  )
  await snap('initial-cdn-mobile')
  await proxies.fill('')
  await ipHeader.waitFor({ state: 'detached' })
  await desktop()
  await click('下一步')
  await text('设置管理员账户')
  assert.match(await setupStep.innerText(), /账户安全/)
  const key = await page.locator('.enroll code').textContent()
  const password = randomBytes(20).toString('hex')
  await page.locator('input[type=password]').fill(password)
  const otp = page.locator('.otp-row input[type=text][inputmode=numeric][autocomplete=one-time-code]')
  await otp.focus()
  assert.equal(await page.locator('.otp-row input').count(), 1)
  assert.equal(await page.locator('.otp-group').count(), 2)
  assert.equal(await page.locator('.otp-slot').count(), 6)
  await page.keyboard.type('0x2')
  assert.equal(await otp.inputValue(), '02')
  await page.locator('.otp-slot').nth(2).locator('.otp-caret').waitFor()
  await otp.selectText()
  const digits = totp(key, -1)
  async function pasteOTP(digits) {
    await otp.evaluate((input, code) => {
      const clipboardData = new DataTransfer()
      clipboardData.setData('text/plain', code.slice(0, 3) + '-' + code.slice(3))
      input.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
    }, digits)
  }
  await pasteOTP(digits)
  assert.equal(await otp.inputValue(), digits)
  await click('完成设置')
  await page.locator('.trend canvas').waitFor()
  await nav('自动更新')
  await text('连接 Docker 更新服务')
  const sidebarVersion = page.locator('aside .version-badge')
  async function checkSidebarVersion() {
    await sidebarVersion.waitFor({ state: 'visible' })
    const version = await sidebarVersion.evaluate((el) => {
      const style = getComputedStyle(el)
      const rect = el.getBoundingClientRect()
      const sidebar = el.closest('aside').getBoundingClientRect()
      return {
        color: style.color,
        background: style.backgroundColor,
        border: style.borderTopWidth,
        bottom: sidebar.bottom - rect.bottom,
        center: rect.left + rect.width / 2 - (sidebar.left + sidebar.width / 2),
      }
    })
    assert.equal(version.color, 'rgb(0, 0, 0)')
    assert.equal(version.background, 'rgba(0, 0, 0, 0)')
    assert.equal(version.border, '0px')
    assert.ok(version.bottom >= 0 && version.bottom <= 32 && Math.abs(version.center) < 2)
  }
  await checkSidebarVersion()
  await text('docker compose up -d --build --no-deps updater')
  await text('PROOFGATE_ALPINE_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/alpine')
  await text('当前版本')
  await text('最新版本')
  assert.ok((await page.locator('.notes li').count()) > 0)
  assert.equal(await button('检查更新').isDisabled(), true)
  const updateSwitch = page.getByRole('switch', { name: '开启自动更新' })
  const acceleration = page.getByRole('switch', { name: '启用加速' })
  const proxyURL = page.getByLabel('代理地址', { exact: true })
  assert.equal(await acceleration.isChecked(), false)
  await page.getByText('启用加速', { exact: true }).click()
  assert.ok(await page.getByRole('radio', { name: '正向代理' }).isChecked())
  await proxyURL.fill('https://proxy.example.com/?token=invalid')
  assert.ok(await button('保存加速设置').isDisabled())
  await proxyURL.fill('http://proxy.example.com:7890')
  await click('保存加速设置')
  await page.getByRole('dialog', { name: '确认 GitHub 加速设置' }).getByLabel('动态口令').waitFor()
  await click('取消')
  await click('撤销修改')
  assert.equal(await acceleration.isChecked(), false)
  assert.equal(await updateSwitch.isDisabled(), true)
  assert.equal(await updateSwitch.isChecked(), false)
  await snap('updates-disconnected')
  await click('升级历史')
  await text('暂无升级记录。仅检查版本不会生成升级记录。')
  await click('版本与计划')
  const revision = 'c'.repeat(40)
  const updatePlan = { enabled: false, time: '04:15', next: 0, last: 0, result: '' }
  let checked = false
  let previous = null
  let historyItems = []
  let updateEvents = []
  await page.route('**/api/updates**', async (route) => {
    if (interrupted) return route.fulfill({ status: 503, json: {} })
    const body = route.request().postDataJSON()
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/history'))
      return route.fulfill({ json: { items: historyItems, total: historyItems.length, page: 1 } })
    if (path.endsWith('/rollback')) {
      assert.deepEqual(body, { source: previous.id, code: '123456', mode: 'program' })
      Object.assign(updatePlan, {
        kind: 'rollback',
        mode: body.mode,
        result: 'queued',
        enabled: false,
        next: 0,
      })
      updateEvents = []
    } else if (path.endsWith('/check')) {
      assert.deepEqual(body, {})
      checked = true
      Object.assign(updatePlan, { kind: 'check', result: 'queued' })
    } else if (path.endsWith('/upgrade')) {
      assert.deepEqual(body, { tag: 'v1.11', revision, code: '123456' })
      Object.assign(updatePlan, { kind: 'upgrade', result: 'running' })
      updateEvents = ['checking', 'available', 'building', 'modules', 'frontend']
    } else if (body) {
      assert.equal(body.enabled, true)
      assert.equal(body.time, '05:42')
      assert.equal(body.code, '123456')
      Object.assign(updatePlan, {
        enabled: true,
        time: body.time,
        next: Date.parse('2026-12-19T05:42:00+08:00') / 1000,
      })
    } else if (checked && updatePlan.result === 'queued') {
      Object.assign(updatePlan, {
        latest: 'v1.11',
        revision,
        result: 'available',
        notes: '- 增加手动检查更新和一键升级。\n- 仅升级到管理员确认过的版本。',
        last: Date.parse('2026-12-18T21:30:00+08:00') / 1000,
      })
    }
    await route.fulfill({
      json: {
        online: true,
        previous,
        events: updateEvents.map((code, i) => ({ code, at: updatePlan.last + i })),
        plan: updatePlan,
      },
    })
  })
  await click('刷新数据')
  await text('更新服务已连接')
  await click('检查更新')
  await text('等待更新服务')
  await page.getByRole('status', { name: '任务进行中' }).waitFor()
  assert.equal(await page.getByRole('progressbar').count(), 0)
  assert.equal(await button('检查更新').isDisabled(), true)
  await text('有新版本')
  await text('增加手动检查更新和一键升级。')
  assert.equal(await updateSwitch.isChecked(), false)
  await updateSwitch.click()
  await page.locator('input[type=time]').fill('05:42')
  await click('保存计划')
  await pasteOTP('123456')
  await click('确认保存')
  await text('自动更新计划已保存')
  assert.equal(await button('保存计划').isDisabled(), true)
  await snap('updates')
  await mobile()
  await snap('updates-mobile')
  await desktop()
  await click('一键升级')
  await page.getByRole('dialog', { name: '确认升级' }).getByText('v1.11', { exact: true }).waitFor()
  await pasteOTP('123456')
  await click('确认升级')
  await text('已提交升级任务')
  await text('正在升级')
  const bar = page.getByRole('progressbar', { name: '升级步骤' })
  assert.equal(await bar.getAttribute('max'), '7')
  assert.equal(await bar.getAttribute('value'), '1')
  await page.getByRole('log').getByText('编译控制台和验证组件').waitFor()
  await snap('update-progress')
  await mobile()
  await snap('update-progress-mobile')
  await desktop()
  updateEvents.push('backend', 'export', 'built', 'stopping')
  await text('升级步骤已完成 2 / 7')
  assert.equal(await bar.getAttribute('value'), '2')
  interrupted = true
  await text('正在重新连接，恢复后补齐日志')
  assert.equal(await bar.getAttribute('value'), '2')
  interrupted = false
  updateEvents.push(
    'backup',
    'verified',
    'launch',
    'health',
    'health_error',
    'rollback',
    'restore',
    'restart',
    'verify_old',
    'rolledback',
  )
  Object.assign(updatePlan, { enabled: false, next: 0, result: 'rolledback' })
  await text('已回滚到旧版')
  await text('回滚步骤已完成 4 / 4')
  assert.equal(await page.getByRole('progressbar', { name: '回滚步骤' }).getAttribute('value'), '4')
  assert.equal(await updateSwitch.isChecked(), false)
  await snap('update-rollback')
  const started = updatePlan.last
  const historyEvents = updateEvents.map((code, i) => ({ code, at: started + i }))
  previous = { id: 'abcd1234efgh5678', before: 'v1.9.1', after: releaseVersion, snapshot: started - 86415 }
  historyItems = [
    {
      id: 'oooo1234ssss5678',
      before: releaseVersion,
      after: releaseVersion,
      target: 'v1.11',
      revision,
      kind: 'auto',
      result: 'rolledback',
      started,
      finished: started + 110,
      snapshot: started + 8,
      events: historyEvents,
    },
    {
      ...previous,
      target: releaseVersion,
      revision,
      kind: 'upgrade',
      result: 'updated',
      started: started - 86500,
      finished: started - 86400,
      events: historyEvents
        .slice(0, 13)
        .concat([
          { code: 'activate', at: started + 14 },
          { code: 'complete', at: started + 15 },
        ])
        .map((e) => ({ ...e, at: e.at - 86500 })),
    },
    {
      id: 'aaaa1234kkkk5678',
      before: 'v1.9',
      after: 'v1.9.1',
      target: 'v1.9.1',
      kind: 'auto',
      result: 'updated',
      started: started - 864000,
      finished: started - 863960,
      events: [],
    },
  ]
  await click('刷新数据')
  await button('一键回滚').waitFor()
  await click('升级历史')
  await text('已自动回滚')
  await text('1 分 50 秒')
  await snap('update-history')
  await mobile()
  await snap('update-history-mobile')
  await desktop()
  await button('详细日志').first().click()
  const details = page.getByRole('dialog', { name: '升级详情' })
  await details.getByText('新版健康检查超时', { exact: true }).waitFor()
  await snap('update-history-details')
  await details.getByRole('button', { name: '关闭' }).click()
  await click('一键回滚')
  await page.getByRole('dialog', { name: '确认版本回滚' }).getByText('v1.9.1', { exact: true }).waitFor()
  const programOnly = page.getByRole('radio', { name: '仅回滚程序' })
  assert.equal(await programOnly.isChecked(), true)
  await page.getByRole('radio', { name: '回滚程序并恢复备份' }).check()
  await page.getByText(/新增的站点配置和业务记录不会自动合并/).waitFor()
  await snap('update-manual-rollback')
  await programOnly.check()
  await snap('update-program-rollback')
  await mobile()
  await snap('update-program-mobile')
  await desktop()
  await pasteOTP('123456')
  await click('确认回滚')
  await text('已提交回滚任务')
  await text('等待更新服务')
  await page.unroute('**/api/updates**')
  await nav('数据总览')
  await page.locator('.trend canvas').waitFor()
  const avatar = button('账户菜单')
  const accountMenu = page.getByRole('menu')
  const menuAnimation = () => accountMenu.evaluate((el) => getComputedStyle(el).animationName)
  const waitForMenuAnimation = () =>
    accountMenu.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)))
  async function checkDropdownExit(panel, close) {
    const exit = await panel.evaluateHandle((el) => {
      const state = { started: false }
      el.addEventListener('animationstart', (event) => {
        if (event.target === el && event.animationName === 'dropdown-out') state.started = true
      })
      return state
    })
    await close()
    await panel.waitFor({ state: 'hidden' })
    assert.ok((await exit.jsonValue()).started)
    await exit.dispose()
  }
  async function checkDialogExit(panel, close) {
    const state = await panel.evaluateHandle((el) => {
      const result = { backdrop: '', finished: false }
      el.addEventListener('animationstart', (event) => {
        if (event.animationName === 'dialog-out' && el.open)
          result.backdrop = getComputedStyle(el, '::backdrop').animationName
      })
      el.addEventListener('animationend', (event) => {
        if (event.animationName === 'dialog-out') result.finished = true
      })
      return result
    })
    await close()
    await panel.waitFor({ state: 'detached' })
    assert.deepEqual(await state.jsonValue(), { backdrop: 'backdrop-out', finished: true })
    await state.dispose()
  }
  const menuItem = (name) => accountMenu.getByRole('menuitem', { name, exact: true })
  async function checkMenuPosition() {
    await accountMenu.waitFor()
    assert.equal(await avatar.getAttribute('aria-expanded'), 'true')
    const trigger = await avatar.boundingBox()
    const panel = await accountMenu.boundingBox()
    assert.equal(trigger.width, 32)
    assert.equal(trigger.height, 32)
    assert.ok(panel.y >= trigger.y + trigger.height)
    assert.ok(Math.abs(panel.x + panel.width - trigger.x - trigger.width) <= 1)
  }
  await avatar.hover()
  assert.equal(await avatar.getAttribute('aria-haspopup'), 'menu')
  assert.equal(await avatar.getAttribute('aria-expanded'), 'false')
  assert.equal(await accountMenu.count(), 0)
  await avatar.click()
  await checkMenuPosition()
  assert.equal(await menuAnimation(), 'none')
  assert.equal(await accountMenu.locator('.account-avatar').innerText(), await avatar.innerText())
  assert.deepEqual(await accountMenu.getByRole('menuitem').allTextContents(), [
    '个人资料',
    '修改密码',
    '设置',
    '退出登录',
  ])
  assert.equal(await accountMenu.getByRole('separator').count(), 1)
  await accountMenu.getByText('未设置邮箱').waitFor()
  await menuItem('个人资料').click()
  const profile = page.getByRole('dialog', { name: '个人资料' })
  const discard = page.getByRole('dialog', { name: '放弃修改？' })
  await profile.getByLabel('姓名').fill('林悦')
  await profile.getByLabel('电子邮件').fill('lin@example.com')
  await page.keyboard.press('Escape')
  await discard.waitFor()
  assert.ok(await button('继续编辑').evaluate((el) => document.activeElement === el))
  await page.keyboard.press('Escape')
  await discard.waitFor({ state: 'detached' })
  assert.equal(await profile.getByLabel('电子邮件').inputValue(), 'lin@example.com')
  await page.mouse.click(8, 8)
  await click('继续编辑')
  assert.equal(await profile.getByLabel('姓名').inputValue(), '林悦')
  await profile.getByRole('button', { name: '关闭', exact: true }).click()
  await discard.getByRole('button', { name: '关闭', exact: true }).click()
  await discard.waitFor({ state: 'detached' })
  assert.equal(await profile.getByLabel('电子邮件').inputValue(), 'lin@example.com')
  await click('取消')
  await click('继续编辑')
  assert.equal(await profile.getByLabel('姓名').inputValue(), '林悦')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await checkDialogExit(page.locator('dialog'), () => click('保存资料'))
  await page.getByRole('status').getByText('个人资料已保存').waitFor()
  assert.equal(await page.locator('aside').getByText('修改密码').count(), 0)
  const changePassword = menuItem('修改密码')
  await avatar.click()
  await changePassword.click()
  const passwordDialog = page.getByRole('dialog', { name: '修改密码' })
  assert.ok(
    await passwordDialog.evaluate((el) => {
      const shade = getComputedStyle(el, '::backdrop')
      return (
        shade.pointerEvents === 'auto' && shade.animationDuration === getComputedStyle(el).animationDuration
      )
    }),
  )
  await checkDialogExit(page.locator('dialog'), async () => {
    await page.keyboard.press('Escape')
    await page.keyboard.press('Escape')
  })
  assert.ok(await avatar.evaluate((el) => el === document.activeElement))
  await avatar.click()
  await changePassword.click()
  await passwordDialog.getByRole('heading').click()
  const surface = await passwordDialog.boundingBox()
  const edge = surface.y + surface.height / 2
  // The border and the scrim both report the dialog as their event target.
  await page.mouse.click(surface.x + 0.5, edge)
  await page.mouse.move(surface.x + 10, edge)
  await page.mouse.down()
  await page.mouse.move(surface.x - 30, edge)
  await page.mouse.up()
  assert.ok(await passwordDialog.evaluate((el) => el.open && !el.inert))
  const sitesLink = await page.locator('aside a[href="#sites"]').boundingBox()
  await checkDialogExit(passwordDialog, () => page.mouse.click(sitesLink.x + 10, sitesLink.y + 10))
  assert.equal(new URL(page.url()).hash, '#dashboard')
  assert.ok(await avatar.evaluate((el) => el === document.activeElement))
  await avatar.click()
  await changePassword.click()
  const newPassword = passwordDialog.getByLabel('新密码', { exact: true })
  await newPassword.fill('unsaved')
  await page.mouse.click(8, 8)
  await discard.waitFor()
  await checkDialogExit(discard, () => page.mouse.click(8, 8))
  assert.equal(await newPassword.inputValue(), 'unsaved')
  await newPassword.fill('')
  await checkDialogExit(passwordDialog, () => page.keyboard.press('Escape'))
  await avatar.click()
  await changePassword.click()
  await click('取消')
  await page.locator('dialog').waitFor({ state: 'detached' })
  await page.reload()
  await avatar.click()
  await accountMenu.getByText('林悦').waitFor()
  await accountMenu.getByText('lin@example.com').waitFor()
  assert.equal(await menuAnimation(), 'dropdown-in')
  await waitForMenuAnimation()
  await checkMenuPosition()
  await snap('account-menu')
  await page.screenshot({
    path: join(root, 'account-preview.png'),
    clip: { x: 1040, y: 0, width: 400, height: 320 },
  })
  await avatar.dblclick()
  await waitForMenuAnimation()
  await checkMenuPosition()
  assert.ok(await accountMenu.evaluate((el) => el.contains(document.activeElement)))
  await checkDropdownExit(accountMenu, () => page.keyboard.press('Escape'))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await avatar.press('ArrowDown')
  await menuItem('设置').click()
  await page.waitForURL((url) => url.hash === '#security')
  await page.getByRole('heading', { name: '安全中心', exact: true }).waitFor()
  const idle = page.getByLabel('空闲超时（分钟）')
  const initialIdle = await idle.inputValue()
  const editedIdle = initialIdle === '50' ? '60' : '50'
  await idle.fill(editedIdle)
  await nav('数据总览')
  await click('继续编辑')
  await page.waitForURL((url) => url.hash === '#security')
  assert.equal(await idle.inputValue(), editedIdle)
  await click('刷新数据')
  await click('继续编辑')
  assert.equal(await idle.inputValue(), editedIdle)
  unloadDecision = 'dismiss'
  const unloadPrompt = page.waitForEvent('dialog')
  await page.evaluate(() => window.setTimeout(() => location.reload(), 0))
  assert.equal((await unloadPrompt).type(), 'beforeunload')
  assert.equal(unloadDecision, undefined)
  assert.equal(await idle.inputValue(), editedIdle)
  unloadDecision = 'accept'
  await page.reload()
  assert.equal(unloadDecision, undefined)
  assert.equal(await idle.inputValue(), initialIdle)
  await idle.fill(editedIdle)
  await click('刷新数据')
  const refreshed = page.waitForResponse(origin + '/api/security')
  await click('放弃修改')
  await refreshed
  await page.locator('.security').waitFor()
  assert.equal(await idle.inputValue(), initialIdle)
  const approval = page.getByLabel('正式恢复数据库需双人审批')
  await approval.check()
  await nav('数据总览')
  await click('放弃修改')
  await page.locator('.trend canvas').waitFor()
  await nav('安全中心')
  assert.ok(!(await approval.isChecked()))
  await idle.fill(editedIdle)
  await click('生成恢复码')
  const dialog = page.getByRole('dialog')
  await dialog.locator('.otp-row input').focus()
  assert.equal(await dialog.locator('.otp-slot').count(), 6)
  await dialog.locator('.otp-caret').waitFor()
  const adminOTP = dialog.getByLabel('动态口令', { exact: true })
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  expectInvalidOTP = true
  await page.route(
    '**/api/security/codes',
    (route) =>
      route.fulfill({ status: 400, json: { code: 'invalid_code', message: '请输入新的动态口令' } }),
    { times: 1 },
  )
  await adminOTP.fill('123456')
  await click('确认生成恢复码')
  await dialog.locator('.otp-invalid .otp-slot').first().locator('.otp-caret').waitFor()
  expectInvalidOTP = false
  assert.equal(await adminOTP.inputValue(), '')
  assert.ok(await adminOTP.evaluate((input) => document.activeElement === input))
  assert.equal(await dialog.locator('.otp-invalid .otp-slot').count(), 6)
  assert.equal(
    await dialog.locator('.otp-invalid').evaluate((el) => getComputedStyle(el).animationName),
    'otp-shake',
  )
  const retryCode = totp(key)
  await page.keyboard.type(retryCode[0])
  await dialog.locator('.otp-invalid').waitFor({ state: 'detached' })
  await page.keyboard.type(retryCode.slice(1))
  assert.equal(await adminOTP.inputValue(), retryCode)
  assert.ok(await adminOTP.isEnabled())
  await page.route(
    '**/api/security/codes',
    async (route) => {
      assert.ok(await adminOTP.isDisabled())
      assert.ok(await button('使用恢复码').isDisabled())
      assert.ok(await button('确认生成恢复码').isDisabled())
      await route.continue()
    },
    { times: 1 },
  )
  const firstMFA = Date.now()
  await click('确认生成恢复码')
  await dialog.locator('.otp-confirmed').waitFor()
  assert.ok(await adminOTP.isDisabled())
  assert.equal(await dialog.locator('.otp-success .otp-slot').count(), 6)
  assert.equal(
    await dialog.locator('.otp-confirmed path').evaluate((el) => getComputedStyle(el).animationName),
    'draw-check',
  )
  const codes = (await page.locator('dialog pre').innerText()).trim().split('\n')
  assert.equal(codes.length, 10)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  async function enterRecoveryCode() {
    await dialog.getByRole('button', { name: '使用恢复码' }).click()
    await dialog.getByLabel('一次性恢复码', { exact: true }).fill(codes.pop())
  }
  await click('已保存恢复码')
  assert.equal(await idle.inputValue(), editedIdle)
  // Exercise save failures and success without spending more of the test account's recovery codes.
  await click('保存安全设置')
  expectInvalidOTP = true
  await page.route(
    '**/api/security/settings',
    (route) => route.fulfill({ status: 400, json: { code: 'invalid_code', message: '设置未保存' } }),
    { times: 1 },
  )
  await adminOTP.fill('123456')
  await click('确认保存安全设置')
  await text('设置未保存')
  expectInvalidOTP = false
  await click('取消')
  await nav('数据总览')
  await click('继续编辑')
  assert.equal(await idle.inputValue(), editedIdle)
  await page.route(
    '**/api/security/settings',
    (route) => {
      assert.equal(route.request().postDataJSON().settings.idle, Number(editedIdle))
      return route.fulfill({ json: {} })
    },
    { times: 1 },
  )
  await page.route(
    '**/api/security',
    async (route) => {
      const response = await route.fetch()
      const json = await response.json()
      json.settings.idle = Number(editedIdle)
      await route.fulfill({ response, json })
    },
    { times: 1 },
  )
  await click('保存安全设置')
  await adminOTP.fill('123456')
  const settingsReload = page.waitForResponse(origin + '/api/security')
  await click('确认保存安全设置')
  await settingsReload
  assert.equal(await idle.inputValue(), editedIdle)
  await nav('数据总览')
  await page.locator('.trend canvas').waitFor()
  await nav('安全中心')
  await idle.waitFor()
  console.log('PASS settings, navigation, data refresh, native reload, unrelated actions and save results')
  const cdp = await context.newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  const authenticator = async () =>
    cdp.send('WebAuthn.addVirtualAuthenticator', {
      options: {
        protocol: 'ctap2',
        transport: 'internal',
        hasResidentKey: true,
        hasUserVerification: true,
        isUserVerified: true,
        automaticPresenceSimulation: true,
      },
    })
  const first = await authenticator()
  await click('绑定通行密钥')
  await page.getByLabel('验证器名称').fill('设备 A')
  await enterRecoveryCode()
  await click('确认绑定通行密钥')
  await dialog.locator('.otp-success > input:disabled').waitFor()
  await text('设备 A')
  await cdp.send('WebAuthn.removeVirtualAuthenticator', first)
  await authenticator()
  await click('绑定通行密钥')
  await page.getByLabel('验证器名称').fill('设备 B')
  await enterRecoveryCode()
  await click('确认绑定通行密钥')
  await text('设备 B')
  await snap('security')
  await mobile()
  await snap('security-mobile')
  await avatar.click()
  await checkMenuPosition()
  await snap('account-menu-mobile')
  await page.locator('h1').first().click()
  await accountMenu.waitFor({ state: 'hidden' })
  await desktop()
  await avatar.click()
  await menuItem('退出登录').click()
  await text('登录控制台')
  assert.equal(await page.locator('.method-divider').innerText(), '或')
  const passwordField = page.getByLabel('密码', { exact: true })
  await click('显示密码')
  assert.equal(await passwordField.getAttribute('type'), 'text')
  assert.equal(await passwordField.getAttribute('autocomplete'), 'current-password')
  await click('隐藏密码')
  assert.equal(await passwordField.getAttribute('type'), 'password')
  await page.setViewportSize({ width: 320, height: 740 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await otp.focus()
  await page.locator('.otp-caret').waitFor()
  await snap('login-mobile-dark')
  await page.emulateMedia({ colorScheme: 'light' })
  await desktop()
  await click('使用通行密钥登录')
  await page.locator('.trend canvas').waitFor()
  console.log('PASS passkey registration, login and recovery codes')
  async function setSiteAppearance(siteId, patch) {
    const current = await context.request.get(origin + '/api/sites/' + siteId + '/appearance', {
      headers: { 'X-Pow-Request': '1', Origin: origin },
    })
    assert.equal(current.status(), 200)
    const body = { ...(await current.json()), ...patch }
    const saved = await context.request.post(origin + '/api/sites/' + siteId + '/appearance', {
      headers: { 'X-Pow-Request': '1', Origin: origin },
      data: body,
    })
    assert.equal(saved.status(), 200)
    return saved.json()
  }
  await page.goto(origin)
  const widget = page.frameLocator('iframe').getByRole('button')
  await widget.waitFor()
  assert.ok((await page.title()).includes('ProofGate'))
  await page.frameLocator('iframe').getByText('ProofGate', { exact: true }).waitFor()
  assert.equal(await page.locator('input[name="proofgate-token"]').count(), 1)
  await text('点击验证（后台配置）')
  assert.equal(await page.locator('.demo-footer .modes').count(), 0)
  await snap('demo')
  await mobile()
  await snap('demo-mobile')
  await page.setViewportSize({ width: 320, height: 740 })
  await snap('demo-compact')
  await desktop()
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await widget.click()
  await text('等待提交')
  const check = widget.locator('.selector path')
  const checkAnimation = () => check.evaluate((el) => getComputedStyle(el).animationName)
  const lineDuration = () =>
    page
      .locator('.flow li')
      .first()
      .evaluate((el) => getComputedStyle(el, '::after').transitionDuration)
  assert.notEqual(await checkAnimation(), 'none')
  assert.notEqual(await lineDuration(), '0s')
  await click('提交验证')
  await text('验证通过')
  assert.equal(await page.locator('.flow li.done').count(), 4)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  assert.equal(await checkAnimation(), 'none')
  assert.equal(await lineDuration(), '0s')
  assert.equal(await check.evaluate((el) => parseFloat(getComputedStyle(el).strokeDashoffset)), 0)
  await snap('success')
  await click('深色主题')
  await setSiteAppearance('local_demo', { mode: 'auto' })
  await page.reload()
  await text('自动验证（后台配置）')
  await button('再试一次').waitFor()
  console.log('PASS interactive and automatic widget, backend verification and responsive layout')
  await setSiteAppearance('local_demo', { mode: 'invisible' })
  await page.reload()
  await text('无感（后台配置）')
  await page.getByLabel('组件语言').selectOption('en')
  assert.equal(await page.locator('iframe').getAttribute('aria-hidden'), 'true')
  await page
    .locator('[role=status]')
    .getByText('Verification complete')
    .or(page.getByText('Verification complete', { exact: true }))
    .first()
    .waitFor()
  await button('再试一次').waitFor()
  await setSiteAppearance('local_demo', { mode: 'managed', size: 'compact' })
  await page.reload()
  await text('托管（后台配置）')
  await page.getByLabel('组件语言').selectOption('en')
  assert.equal(await page.locator('iframe').getAttribute('height'), '60')
  await page.frameLocator('iframe').getByText('Verified', { exact: true }).waitFor()
  await button('再试一次').waitFor()
  await setSiteAppearance('local_demo', { mode: 'click', size: 'normal' })
  console.log('PASS server-dispatched auto, invisible and managed modes, compact sizing and English text')
  await page.getByText('接入指南', { exact: true }).click()
  await page.getByText('2. 在网页中嵌入组件').waitFor()
  await page.goto(origin + '/admin')
  await page.locator('.trend canvas').waitFor()
  await snap('dashboard')
  await mobile()
  await snap('dashboard-mobile')
  await page.setViewportSize({ width: 320, height: 740 })
  await snap('dashboard-compact')
  const drawerButton = button('展开侧栏')
  await drawerButton.click()
  await page.locator('aside.open').waitFor()
  await checkSidebarVersion()
  await snap('sidebar-version-mobile')
  await page.keyboard.press('Escape')
  await page.locator('aside').waitFor({ state: 'hidden' })
  assert.ok(await drawerButton.evaluate((el) => document.activeElement === el))
  await desktop()
  const timeRange = page.getByLabel('时间范围', { exact: true })
  const pickerAnimation = (select) =>
    select.evaluate((el) => getComputedStyle(el, '::picker(select)').animationName)
  const customPicker = await timeRange.evaluate((el) => getComputedStyle(el).appearance === 'base-select')
  if (customPicker) assert.equal(await pickerAnimation(timeRange), 'none')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  if (customPicker) {
    await timeRange.click()
    assert.equal(await pickerAnimation(timeRange), 'dropdown-in')
    await page.keyboard.press('Escape')
    assert.equal(await pickerAnimation(timeRange), 'dropdown-out')
    await timeRange.locator('option').first().waitFor({ state: 'hidden' })
  }
  await timeRange.selectOption('168')
  const filterPanel = page.locator('.filter-panel')
  await click('筛选')
  assert.equal(await filterPanel.evaluate((el) => getComputedStyle(el).animationName), 'dropdown-in')
  const actionPicker = filterPanel.getByLabel('业务动作')
  if (customPicker) {
    await actionPicker.click()
    await actionPicker.locator('option').first().waitFor({ state: 'visible' })
    await page.keyboard.press('Escape')
    await actionPicker.locator('option').first().waitFor({ state: 'hidden' })
    assert.equal(await button('筛选').getAttribute('aria-expanded'), 'true')
  }
  await actionPicker.selectOption('demo')
  await page.getByLabel('策略版本', { exact: true }).press('Escape')
  assert.equal(await button('筛选').getAttribute('aria-expanded'), 'false')
  await click('筛选')
  assert.equal(await actionPicker.inputValue(), 'demo')
  await click('重置筛选')
  assert.equal(await actionPicker.inputValue(), '')
  await checkDropdownExit(filterPanel, () => page.locator('main h1').click())
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const phone = await browser.newPage({
    storageState: await context.storageState(),
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  })
  await phone.goto(origin + '/admin')
  const phoneRange = phone.getByLabel('时间范围', { exact: true })
  assert.ok(await phone.evaluate(() => matchMedia('(pointer: coarse)').matches))
  if (customPicker) {
    assert.equal(await phoneRange.evaluate((el) => getComputedStyle(el).appearance), 'base-select')
    await phoneRange.tap()
    assert.equal(await pickerAnimation(phoneRange), 'dropdown-in')
    const week = phoneRange.locator('option[value="168"]')
    await week.tap()
    assert.equal(await pickerAnimation(phoneRange), 'dropdown-out')
    await week.waitFor({ state: 'hidden' })
    assert.equal(await phoneRange.inputValue(), '168')
    await phone.emulateMedia({ reducedMotion: 'reduce' })
    await phoneRange.tap()
    assert.equal(await pickerAnimation(phoneRange), 'none')
    await phone.locator('main h1').tap()
    await week.waitFor({ state: 'hidden' })
  }
  // Exercise touch browsers without customizable select support on the same build.
  await phone.addInitScript(() => {
    const supports = CSS.supports.bind(CSS)
    CSS.supports = (...args) => !args.join(' ').includes('base-select') && supports(...args)
  })
  await phone.emulateMedia({ reducedMotion: 'no-preference' })
  await phone.reload()
  const list = phone.getByRole('listbox')
  const combo = (name) => phone.getByRole('combobox', { name, exact: true })
  const rangeButton = combo('时间范围')
  await rangeButton.tap()
  assert.equal(await phone.locator('select:visible').count(), 0)
  assert.equal(await list.evaluate((el) => getComputedStyle(el).animationName), 'dropdown-in')
  await checkDropdownExit(list, () => list.getByRole('option', { name: '最近 7 天' }).tap())
  assert.equal(await rangeButton.innerText(), '最近 7 天')
  await rangeButton.tap()
  await list.waitFor()
  await phone.locator('main h1').tap()
  await list.waitFor({ state: 'hidden' })
  await phone.getByRole('button', { name: '筛选', exact: true }).tap()
  await combo('业务动作').tap()
  await list.waitFor()
  await phone.keyboard.press('Escape')
  await list.waitFor({ state: 'hidden' })
  assert.ok(await combo('业务动作').isVisible())
  await phone.goto(origin + '/admin#backups')
  await phone.getByRole('button', { name: '编辑计划' }).tap()
  await combo('基准时间').tap()
  const lastHour = list.getByRole('option', { name: '23:00' })
  await lastHour.tap()
  await list.waitFor({ state: 'hidden' })
  assert.equal(await combo('基准时间').innerText(), '23:00')
  assert.equal(await phone.locator('dialog select').last().inputValue(), '23')
  const planDialog = phone.locator('dialog[aria-label="自动备份计划"]')
  const phoneDiscard = phone.getByRole('dialog', { name: '放弃修改？' })
  await phone.keyboard.press('Escape')
  await phoneDiscard.getByRole('button', { name: '继续编辑' }).tap()
  await phoneDiscard.waitFor({ state: 'detached' })
  assert.equal(await combo('基准时间').innerText(), '23:00')
  await phone.touchscreen.tap(4, 100)
  await phoneDiscard.getByRole('button', { name: '继续编辑' }).tap()
  await phoneDiscard.waitFor({ state: 'detached' })
  await planDialog.getByRole('button', { name: '取消' }).tap()
  await phoneDiscard.getByRole('button', { name: '继续编辑' }).tap()
  await phoneDiscard.waitFor({ state: 'detached' })
  assert.equal(await combo('基准时间').innerText(), '23:00')
  await planDialog.getByRole('button', { name: '关闭', exact: true }).tap()
  await phoneDiscard.waitFor()
  await checkDialogExit(planDialog, () => phoneDiscard.getByRole('button', { name: '放弃修改' }).tap())
  await phone.getByRole('button', { name: '编辑计划' }).tap()
  assert.notEqual(await combo('基准时间').innerText(), '23:00')
  await checkDialogExit(phone.locator('dialog'), () => phone.touchscreen.tap(4, 100))
  await phone.close()
  console.log('PASS web setup, TOTP enrollment, real dashboard')
  await nav('站点管理')
  const sitePort = await port()
  // A second HTTP origin, served by an independent business backend.
  const host = 'http://127.0.0.1:' + sitePort
  await click('添加站点')
  await page.locator('dialog').getByRole('button', { name: '添加站点' }).click()
  assert.equal(await page.locator('dialog .field-error').count(), 2)
  const invalidName = page.getByLabel('站点名称', { exact: true })
  assert.ok(await invalidName.evaluate((input) => input === document.activeElement))
  assert.equal(await invalidName.getAttribute('aria-invalid'), 'true')
  await page.locator('dialog input').first().fill('业务接入示例')
  await page.locator('textarea').fill(host)
  assert.equal(await page.locator('dialog .field-error').count(), 0)
  assert.equal(await invalidName.getAttribute('aria-invalid'), null)
  await page.locator('dialog input').last().fill('contact')
  await page.locator('dialog').getByRole('button', { name: '添加站点' }).click()
  await click('显示')
  const [id, secret] = await page.locator('dialog code').allTextContents()
  await click('已妥善保存')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await click('密钥记录')
  await text('站点凭据 v1')
  await checkDialogExit(page.locator('dialog'), () => dialog.getByRole('button', { name: '关闭' }).click())
  await click('轮换密钥')
  await page.getByLabel('重叠期（分钟）').fill('30')
  await page.getByLabel('业务反馈', { exact: true }).uncheck()
  await snap('rotation')
  await click('取消')
  await discard.waitFor()
  await checkDialogExit(page.locator('dialog[aria-label="轮换密钥"]'), () => click('放弃修改'))
  await click('轮换密钥')
  assert.equal(await page.getByLabel('重叠期（分钟）').inputValue(), '15')
  assert.ok(await page.getByLabel('业务反馈', { exact: true }).isChecked())
  await checkDialogExit(page.locator('dialog'), () => click('取消'))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page
    .locator('article')
    .filter({ hasText: '业务接入示例' })
    .getByRole('button', { name: '外观与交互' })
    .click()
  await page.getByPlaceholder('ProofGate').fill('Test Brand')
  await page.getByRole('button', { name: /无感/ }).click()
  await page.locator('dialog .invisible-preview').waitFor()
  await page.getByRole('button', { name: /点击验证/ }).click()
  await page.getByRole('button', { name: /紧凑型/ }).click()
  await page.keyboard.press('Escape')
  await click('继续编辑')
  assert.equal(await page.getByPlaceholder('ProofGate').inputValue(), 'Test Brand')
  assert.equal(await page.getByRole('button', { name: /紧凑型/ }).getAttribute('aria-pressed'), 'true')
  assert.equal((await page.locator('dialog .preview').boundingBox()).height, 60)
  await snap('appearance-compact')
  await click('保存外观')
  await page.getByText('已更新组件外观').waitFor()
  const savedAppearance = await (await context.request.get(origin + '/v1/appearance/' + id)).json()
  assert.equal(savedAppearance.brand, 'Test Brand')
  assert.equal(savedAppearance.mode, 'click')
  await snap('sites')
  await mobile()
  await snap('sites-mobile')
  await desktop()
  await page.locator('article').filter({ hasText: '业务接入示例' }).getByText('接入指南').click()
  assert.ok((await page.locator('.guide pre').first().textContent()).includes(host))
  assert.ok((await page.locator('.guide pre').first().textContent()).includes('contact'))
  let alternativeCode = ''
  local = example({
    origin: host,
    service: origin,
    site: id,
    secret,
    deliverAlternative: async ({ code }) => {
      alternativeCode = code
      return true
    },
  })
  local.listen(sitePort, '127.0.0.1')
  await once(local, 'listening')
  const customer = await context.newPage()
  customer.on('pageerror', (e) => errors.push(e.message))
  customer.setDefaultTimeout(9000)
  await customer.goto(host)
  await customer.locator('iframe[width="258"][height="60"]').waitFor()
  await customer.frameLocator('iframe').getByText('Test Brand').waitFor({ state: 'attached' })
  assert.equal((await customer.frameLocator('iframe').getByRole('button').boundingBox()).height, 60)
  assert.equal(await customer.evaluate(() => window.ProofGate.version), '1.4.1')
  await customer.frameLocator('iframe').getByRole('button').click()
  await customer.getByText('提交表单').click()
  await customer.getByText('服务端复验通过').waitFor()
  await customer.evaluate(
    (site) =>
      window.ProofGate.render('#pow', {
        site,
        challenge: '/captcha/challenge',
        size: 'normal',
        mode: 'invisible',
      }) && true,
    id,
  )
  await customer.frameLocator('iframe').getByText('Test Brand').waitFor()
  assert.equal(await customer.locator('iframe').getAttribute('height'), '82')
  assert.equal(await customer.locator('iframe').getAttribute('aria-hidden'), null)
  await customer.close()
  const [compiled] = await build({
    plugins: [vue()],
    configFile: false,
    logLevel: 'error',
    define: { 'process.env.NODE_ENV': JSON.stringify('production') },
    build: {
      write: false,
      lib: { entry: resolve('tests/frameworks.ts'), name: 'PowTest', formats: ['iife'] },
    },
  })
  const source = compiled.output.find((v) => v.type === 'chunk').code
  await setSiteAppearance(id, { mode: 'managed' })
  for (const kind of ['vue', 'react', 'button']) {
    const client = await context.newPage()
    client.setDefaultTimeout(9000)
    client.on('pageerror', (e) => errors.push(e.message))
    await client.goto(host)
    await client.evaluate(() => widget.destroy())
    await client.addScriptTag({ content: source })
    await client.evaluate(([kind, site]) => window.PowTest.mount(kind, site), [kind, id])
    const submitted = client.waitForResponse((r) => r.url() === host + '/submit').catch(() => null)
    await client.getByRole('button', { name: '提交', exact: true }).click()
    assert.equal((await submitted)?.status(), 200)
    await client.close()
  }
  await setSiteAppearance(id, { mode: 'click' })
  console.log('PASS native form submit, Vue and React forms')
  console.log('PASS new site and cross-origin iframe on a separate Node.js business server')
  await nav('风控策略')
  const policySite = page.getByLabel('选择站点', { exact: true })
  await policySite.selectOption(id)
  const work = page.locator('input[type=number]').first()
  const lowPower = page.getByLabel('移动端低功耗模式')
  await lowPower.check()
  assert.ok(await button('撤销修改').isEnabled())
  await lowPower.uncheck()
  await click('添加规则')
  assert.ok(await button('发布策略').isEnabled())
  const firstRule = page.getByLabel('规则名称')
  await firstRule.fill('首次添加')
  await click('增加条件组')
  await page.getByLabel('条件阈值').last().fill('37')
  const savedRule = await page.evaluate((site) => {
    const key = Object.keys(sessionStorage).find(
      (k) => k.startsWith('proofgate.draft.') && k.includes('.' + site + '.'),
    )
    return key && JSON.parse(sessionStorage.getItem(key)).mine.rules[0]
  }, id)
  assert.equal(savedRule.name, '首次添加')
  assert.equal(savedRule.groups[0].conditions[0].value, 37)
  await nav('数据总览')
  await click('保留草稿并继续')
  await page.locator('.trend canvas').waitFor()
  await nav('风控策略')
  assert.equal(await firstRule.inputValue(), '首次添加')
  assert.equal(await page.getByLabel('条件阈值').last().inputValue(), '37')
  await click('删除规则')
  assert.ok(await button('发布策略').isDisabled())
  const desktopLimit = page.getByLabel('桌面时限（毫秒）')
  await desktopLimit.fill('3500')
  assert.ok(await button('撤销修改').isEnabled())
  await desktopLimit.fill('5000')
  assert.ok(await button('撤销修改').isDisabled())
  await work.fill('310')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await policySite.selectOption('local_demo')
  assert.equal(await discard.evaluate((el) => getComputedStyle(el).animationName), 'dialog-in')
  await checkDialogExit(page.locator('dialog'), () => click('继续编辑'))
  assert.equal(await policySite.inputValue(), id)
  assert.equal(await work.inputValue(), '310')
  await nav('数据总览')
  await discard.waitFor()
  await page.keyboard.press('Escape')
  await page.waitForURL((url) => url.hash === '#policy')
  assert.equal(await work.inputValue(), '310')
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await policySite.selectOption('local_demo')
  await click('保留草稿并继续')
  await policySite.selectOption(id)
  assert.equal(await work.inputValue(), '310')
  // A second editor publishes while this tab still holds a v1 draft.
  const other = (await (await context.request.get(origin + '/api/sites')).json()).sites.find(
    (s) => s.id === id,
  )
  other.policy.work = 315
  other.policy.rollout = 10
  const changed = await context.request.post(origin + '/api/sites/' + id, {
    headers: { Origin: origin, 'X-Pow-Request': '1' },
    data: { ...other, code: codes.pop() },
  })
  assert.equal(changed.status(), 200)
  await click('刷新数据')
  await click('保留草稿并继续')
  await page.getByLabel('work 冲突处理').selectOption('mine')
  await click('合并并重新模拟')
  await page
    .locator('dialog')
    .getByText(/风险处置 10%.*100%/)
    .waitFor()
  await page
    .locator('dialog')
    .getByText(/条样本/)
    .first()
    .waitFor()
  await page.locator('dialog .form-actions').getByText('关闭').click()
  assert.equal(await work.inputValue(), '310')
  await page.getByLabel('策略生效比例', { exact: false }).fill('100')
  await work.fill('320')
  await click('发布策略')
  await enterRecoveryCode()
  await text('发布前评估 · 近 7 天全部动作')
  await click('确认发布')
  await page.getByText(/v3 · 运行中/).waitFor()
  await snap('policy')
  await nav('风控策略')
  await click('发布评估')
  await text('发布后实际结果')
  await page.locator('tbody').getByText('contact · 100%').first().waitFor()
  await snap('evaluation')
  await mobile()
  await snap('evaluation-mobile')
  await button('发布评估').press('Home')
  assert.equal(await button('策略配置').getAttribute('aria-pressed'), 'true')
  await desktop()
  await click('策略配置')
  await page.locator('[aria-label="策略范围"]').selectOption('contact')
  await click('设置独立策略')
  await page.getByLabel('业务模板', { exact: true }).selectOption('sms')
  await click('应用到当前动作')
  assert.equal(await page.getByPlaceholder('未知', { exact: true }).inputValue(), '25')
  await page.getByLabel('策略生效比例', { exact: false }).fill('25')
  await page.getByLabel('灰度期间自动回滚').check()
  await click('添加规则')
  await page.getByLabel('规则名称').fill('复核演练')
  await page.getByLabel('信号', { exact: true }).selectOption('score')
  await page.getByLabel('条件阈值').fill('0')
  await click('增加条件组')
  await page.getByLabel('条件阈值').last().fill('0')
  await page.locator('summary').filter({ hasText: '生效时段' }).click()
  await page.getByLabel('失效时间', { exact: true }).fill('2099-01-01T00:00')
  await snap('nested-rules')
  await mobile()
  await snap('nested-mobile')
  await desktop()
  await click('历史模拟')
  await page.locator('dialog').getByText('复核演练', { exact: false }).waitFor()
  await snap('simulation')
  await click('关闭')
  await click('撤销修改')
  await page.getByLabel('策略范围', { exact: true }).selectOption('')
  await work.fill('330')
  await button('策略配置').press('ArrowRight')
  await click('继续编辑')
  assert.equal(await button('策略配置').getAttribute('aria-pressed'), 'true')
  assert.equal(await work.inputValue(), '330')
  await click('发布评估')
  await click('放弃修改')
  await text('发布后实际结果')
  await click('策略配置')
  assert.equal(await work.inputValue(), '320')
  await work.fill('330')
  await click('决策复核')
  await click('保留草稿并继续')
  await page.getByRole('button', { name: '复核', exact: true }).first().click()
  await click('标记正常')
  await page.getByText('正常 / —', { exact: true }).first().waitFor()
  await click('版本历史')
  await page.getByText('查看与回滚').first().click()
  await enterRecoveryCode()
  await click('回滚到此版本')
  const rollback = page.getByRole('dialog', { name: /回滚到版本 v/ })
  await rollback.getByRole('button', { name: '取消' }).click()
  await click('回滚到此版本')
  await rollback.getByRole('button', { name: '放弃草稿并回滚' }).click()
  await page.getByText(/v4 · 运行中/).waitFor()
  await click('封禁名单')
  await click('添加封禁')
  await page.locator('dialog input').first().fill('192.0.2.11')
  await page.keyboard.press('Escape')
  await click('放弃修改')
  await page.locator('dialog').waitFor({ state: 'detached' })
  await click('添加封禁')
  assert.equal(await page.locator('dialog input').first().inputValue(), '')
  await page.locator('dialog input').first().fill('192.0.2.10')
  await click('确认封禁')
  await click('解除封禁')
  await click('策略配置')
  await page.getByLabel('策略范围', { exact: true }).selectOption('')
  for (const [method, ver] of [
    ['argon2id', 5],
    ['scrypt', 6],
  ]) {
    await page.getByLabel('计算算法', { exact: true }).selectOption(method)
    await page.getByLabel('算法版本', { exact: true }).selectOption('2')
    await page.getByLabel('移动端低功耗模式').check()
    await click('发布策略')
    await enterRecoveryCode()
    await text('发布前评估 · 近 7 天全部动作')
    await click('确认发布')
    await text('v' + ver + ' · 运行中')
    const guest = await context.newPage()
    guest.setDefaultTimeout(8000)
    guest.on('pageerror', (e) => errors.push(e.message))
    await guest.addInitScript(
      (offset) => {
        const now = Date.now
        Date.now = () => now() + offset
      },
      method === 'argon2id' ? 600000 : -600000,
    )
    await guest.goto(host)
    const frame = guest.frameLocator('iframe')
    const fbutton = frame.getByRole('button')
    if (method === 'argon2id') {
      await fbutton.evaluate((el) => {
        const doc = el.ownerDocument
        Object.defineProperty(doc, 'hidden', { value: true, configurable: true })
      })
      await fbutton.click()
      await frame.getByText('已暂停').waitFor()
      await fbutton.evaluate((el) => {
        const doc = el.ownerDocument,
          win = doc.defaultView
        const real = win.performance.now.bind(win.performance)
        win.performance.now = () => real() + 400000
        delete doc.hidden
        doc.dispatchEvent(new Event('visibilitychange'))
        delete win.performance.now
      })
      await frame.getByText('验证已过期').waitFor()
    }
    const observed = guest.waitForRequest(
      (r) => r.url().endsWith('/v1/observations') && r.postDataJSON().outcome === 'solved',
    )
    const started = guest.waitForResponse((r) => r.url().endsWith('/captcha/challenge'))
    // Simulate the page-visibility transition before the challenge reaches its worker.
    await fbutton.evaluate((el) =>
      Object.defineProperty(el.ownerDocument, 'hidden', { configurable: true, value: true }),
    )
    await fbutton.click()
    const params = (await (await started).json()).parameters
    assert.equal(params.algorithm, method.toUpperCase())
    const lifetime = params.expiresAt * 1000 - Number(params.data.issuedAtMs)
    assert.ok(lifetime > 29000 && lifetime <= 300000)
    assert.equal(params.data.profile, '2')
    assert.equal(params.data.duty, '40')
    assert.equal(params.data.memoryKiB, '2048')
    await frame.getByText('已暂停').waitFor()
    await fbutton.evaluate((el) => {
      delete el.ownerDocument.hidden
      el.ownerDocument.dispatchEvent(new Event('visibilitychange'))
    })
    await guest.getByText('提交表单').click()
    await guest.getByText('服务端复验通过').waitFor()
    const phases = (await observed).postDataJSON().timings
    assert.ok(phases.pausedMs >= 0 && phases.wasmMs >= 0 && phases.verifyMs >= 0 && phases.issueMs >= 0)
    await guest.close()
  }
  console.log('PASS Argon2id and Scrypt browser WASM, clock skew, pause/resume and Go verification')
  const wasmAsset = await context.request.get(origin + '/pow-kdf.wasm')
  assert.equal(wasmAsset.headers()['cache-control'], 'no-store')
  const digest = createHash('sha256')
    .update(await wasmAsset.body())
    .digest('hex')
    .slice(0, 24)
  const hashed = await context.request.get(origin + '/assets/pow-kdf-' + digest + '.wasm')
  assert.match(hashed.headers()['cache-control'], /immutable/)
  assert.deepEqual(await hashed.body(), await wasmAsset.body())
  const slow = await context.newPage()
  await slow.route(/pow-kdf-.*wasm$/, async (route) => {
    await new Promise((done) => setTimeout(done, 8500))
    await route.abort().catch(() => {})
  })
  await slow.goto(host)
  const timeout = slow.waitForRequest((r) => r.url().endsWith('/v1/observations'), { timeout: 12000 })
  await slow.frameLocator('iframe').getByRole('button').click()
  assert.equal((await timeout).postDataJSON().outcome, 'resource_timeout')
  await slow.close()
  console.log('PASS drafts, conflict merge, expiry, phase timings and resource timeout')
  const alternate = await context.newPage()
  alternate.setDefaultTimeout(9000)
  await alternate.addInitScript(() => Object.defineProperty(window, 'WebAssembly', { value: undefined }))
  await alternate.goto(host)
  const alternativeIssued = alternate.waitForResponse((r) => r.url().endsWith('/captcha/challenge'))
  const failed = alternate.waitForRequest((r) => r.url().endsWith('/v1/observations'))
  await alternate.frameLocator('iframe').getByRole('button').click()
  assert.equal((await failed).postDataJSON().outcome, 'unsupported')
  await alternate.getByRole('button', { name: '使用其他验证方式' }).press('Enter')
  const field = alternate.getByLabel('业务验证口令')
  await field.waitFor()
  await field.fill(alternativeCode)
  await field.press('Enter')
  await alternate.getByText('业务端独立核验通过').waitFor()
  const replay = await alternate.evaluate(
    async (code) =>
      (
        await fetch('/alternative/submit', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ code }),
        })
      ).status,
    alternativeCode,
  )
  assert.equal(replay, 403)
  const operation = (await (await alternativeIssued).json()).parameters.data.operation
  const business = await (
    await context.request.get(origin + '/api/analysis?section=business&site=' + id + '&version=6')
  ).json()
  assert.equal(business.items[0].alternative, 1)
  assert.equal(business.items[0].completed, 2)
  assert.equal(business.items[0].verified, 1)
  const postCost = async (data) => {
    const r = await context.request.post(origin + '/v1/feedback', {
      headers: { Authorization: 'Bearer ' + secret },
      data: { site: id, operation, computeMicros: 100, smsMicros: 0, otherMicros: 0, ...data },
    })
    assert.equal(r.status(), 200)
  }
  const original = randomBytes(18).toString('hex')
  await postCost({ kind: 'cost', event: original })
  await postCost({
    kind: 'adjust',
    event: randomBytes(18).toString('hex'),
    previous: original,
    computeMicros: 95,
  })
  await alternate.close()
  console.log('PASS unsupported WASM, keyboard alternative and replay rejection')
  await nav('验证日志')
  await page.locator('tbody tr').first().waitFor()
  await snap('logs')
  await nav('成员与权限')
  await text('当前账号')
  await nav('操作审计')
  await page.getByText('查看详情').first().click()
  await click('关闭')
  console.log('PASS policy publishing, rollback, ban lifecycle and audit')
  await nav('实时监控')
  await text('近一分钟接口请求')
  await click('暂停刷新')
  await snap('monitor')
  await click('继续刷新')
  await nav('分析报告')
  await page.locator('.report-card tbody tr').first().waitFor()
  await click('风险分布')
  await page.locator('.risk-track').waitFor()
  await snap('risk')
  await click('规则效果')
  await page.getByText('正常占复核').waitFor()
  await click('设备与计算')
  await page.getByLabel('设备维度').selectOption('algorithm')
  await text('SCRYPT')
  await text('ARGON2ID')
  await snap('analysis')
  await page.getByLabel('设备维度').selectOption('profile')
  await text('SCRYPT v2')
  await click('对照与成本')
  await text('风控对照实验')
  await text('业务成本')
  await snap('experiments')
  await mobile()
  await snap('experiments-mobile')
  await desktop()
  await click('过观察期')
  await text('过观察期 · 回滚依据')
  await click('实时决策')
  await text('业务成本')
  await click('费用对账')
  await text('每日结算明细')
  await page.getByLabel('匿名操作编号').fill(operation)
  await click('查询单笔')
  await page.getByText('关联前序 ' + original).waitFor()
  await page.getByText(/冲正 · /).waitFor()
  await click('刷新汇总')
  await page.locator('.report-card tbody tr').first().waitFor()
  await page.getByLabel('匿名操作编号').fill('')
  await snap('billing')
  await mobile()
  await snap('billing-mobile')
  await desktop()
  await click('对照与成本')
  await page.getByLabel('对照方式').selectOption('rollout')
  await text('业务成本')
  await click('设备与计算')
  await text('SCRYPT v2')
  await mobile()
  await snap('analysis-mobile')
  await desktop()
  await page.locator('aside nav a[href="#alerts"]').click()
  await click('告警阈值')
  await page.getByLabel('每秒请求峰值', { exact: true }).fill('1')
  await click('保存阈值')
  const alert = page.locator('.incident').filter({ hasText: '流量峰值' }).first()
  await alert.getByRole('button', { name: '确认告警' }).click()
  await alert.getByText('已确认', { exact: true }).waitFor()
  await snap('alerts')
  await click('告警阈值')
  const peak = page.getByLabel('每秒请求峰值', { exact: true })
  await peak.fill('0')
  await click('保存阈值')
  await dialog.locator('.field-error').waitFor()
  await click('恢复默认值')
  await dialog.locator('.field-error').waitFor({ state: 'detached' })
  assert.equal(await peak.getAttribute('aria-invalid'), null)
  await click('保存阈值')
  await click('恢复记录')
  await text('流量峰值')
  console.log('PASS monitoring, risk, rule and algorithm reports, alert acknowledgement and recovery')
  let releaseBackups
  const pendingBackups = new Promise((resolve) => (releaseBackups = resolve))
  await page.route(
    '**/api/backups',
    async (route) => {
      await pendingBackups
      await route.continue()
    },
    { times: 1 },
  )
  await nav('备份与恢复')
  const skeleton = page.locator('main [aria-busy=true] .summary .skeleton')
  await skeleton.first().waitFor()
  assert.equal(await skeleton.count(), 3)
  releaseBackups()
  await click('编辑计划')
  assert.equal(await skeleton.count(), 0)
  await page.locator('dialog select').first().selectOption('12')
  let releasePlan
  const pendingPlan = new Promise((resolve) => (releasePlan = resolve))
  await page.route(
    '**/api/backups/plan',
    async (route) => {
      await pendingPlan
      await route.continue()
    },
    { times: 1 },
  )
  await click('保存计划')
  await dialog.locator('.modal-body[aria-busy=true]').waitFor()
  await dialog.getByRole('status').locator('.spin').waitFor()
  await page.mouse.click(8, 8)
  await page.keyboard.press('Escape')
  assert.equal(await discard.count(), 0)
  assert.ok(await dialog.evaluate((el) => el.open && !el.inert))
  releasePlan()
  await text('每 12 小时')
  await page.getByRole('status').getByText('自动备份计划已更新').waitFor()
  await click('立即备份')
  await page.locator('dialog input').fill('本地还原演练')
  await click('开始备份')
  await text('已校验')
  const pin = button('标记保留')
  const unpin = button('取消保留')
  const backupRow = await pin.locator('xpath=ancestor::tr').elementHandle()
  const reads = []
  const trackReads = (r) => {
    if (r.method() === 'GET' && r.url() === origin + '/api/backups') reads.push(r.url())
  }
  page.on('request', trackReads)
  let releasePin
  const pendingPin = new Promise((resolve) => (releasePin = resolve))
  await page.route(
    '**/api/backups/*/pin',
    async (route) => {
      await pendingPin
      await route.continue()
    },
    { times: 1 },
  )
  await pin.click()
  await page.locator('tr[aria-busy=true] [role=status] .spin').waitFor()
  assert.equal(await dialog.count(), 0)
  releasePin()
  await unpin.waitFor()
  assert.ok(await button('删除本地备份').isDisabled())
  assert.ok(await backupRow.evaluate((el) => el.isConnected && el.getAttribute('aria-busy') === 'false'))
  const toast = page.locator('[role=status] .toast')
  await toast.getByText('已标记保留').waitFor()
  assert.ok(
    await toast.evaluate(
      (el) =>
        el.getBoundingClientRect().top >= document.querySelector('.console').getBoundingClientRect().bottom,
    ),
  )
  await toast.hover()
  await page.waitForTimeout(3800)
  assert.ok(await toast.isVisible())
  await button('关闭提示').focus()
  await unpin.hover()
  await page.waitForTimeout(3800)
  assert.ok(await toast.isVisible())
  await unpin.focus()
  await toast.waitFor({ state: 'detached' })
  await unpin.click()
  await toast.getByText('已取消保留').waitFor()
  assert.ok(await button('删除本地备份').isEnabled())
  await click('关闭提示')
  await toast.waitFor({ state: 'detached' })
  expectPinFailure = true
  await page.route(
    '**/api/backups/*/pin',
    (route) => route.fulfill({ status: 409, json: { code: 'busy', message: '备份任务正在执行' } }),
    { times: 1 },
  )
  await pin.click()
  await toast.getByText('备份任务正在执行').waitFor()
  expectPinFailure = false
  assert.ok(await pin.isEnabled())
  assert.ok(await button('删除本地备份').isEnabled())
  assert.equal(await dialog.count(), 0)
  await click('关闭提示')
  assert.deepEqual(reads, [])
  page.off('request', trackReads)
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  const marker = page.locator('.section-tabs .marker')
  const start = await marker.boundingBox()
  await button('备份历史').press('ArrowRight')
  await text('调整保留状态')
  await marker.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)))
  assert.ok((await marker.boundingBox()).x > start.x)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  assert.equal(await marker.evaluate((el) => getComputedStyle(el).transitionDuration), '0s')
  await click('备份历史')
  await snap('backups')
  await mobile()
  await snap('backups-mobile')
  await desktop()
  await click('试恢复')
  await click('继续正式恢复')
  const confirmation = await page.locator('dialog code').textContent()
  await page.locator('dialog input').first().fill(confirmation)
  await enterRecoveryCode()
  // The real account limiter admits eight immediate reauths and refills
  // one every 15 seconds. Let requests nine and ten earn their slots.
  await page.waitForTimeout(Math.max(0, firstMFA + 16000 - Date.now()))
  await click('确认正式恢复')
  await text('登录控制台')
  await snap('login')
  await click('使用恢复码')
  await page.getByLabel('一次性恢复码', { exact: true }).fill('a'.repeat(22))
  await click('使用动态口令')
  assert.equal(await otp.inputValue(), '')
  await page.getByPlaceholder('输入管理员账号').fill('admin')
  await page.locator('input[type=password]').fill(password)
  expectDeniedLogin = true
  await page.route(
    '**/api/login',
    async (route) => {
      await page.locator('.otp-row input:disabled').waitFor()
      assert.ok(await button('使用恢复码').isDisabled())
      assert.ok(await page.locator('input[type=password]').isDisabled())
      await route.fulfill({ status: 401, json: { code: 'access_denied', message: '动态口令验证失败' } })
    },
    { times: 1 },
  )
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await otp.pressSequentially('123456')
  await text('动态口令验证失败')
  expectDeniedLogin = false
  await page.locator('.otp-slot').first().locator('.otp-caret').waitFor()
  assert.equal(await otp.inputValue(), '')
  assert.ok(await otp.evaluate((input) => document.activeElement === input))
  const failedRow = page.locator('.otp-invalid')
  await failedRow.waitFor()
  assert.equal(await failedRow.evaluate((el) => getComputedStyle(el).animationName), 'otp-shake')
  await page.emulateMedia({ reducedMotion: 'reduce' })
  assert.equal(await failedRow.evaluate((el) => getComputedStyle(el).animationName), 'none')
  const borders = await failedRow
    .locator('.otp-slot')
    .evaluateAll((slots) => slots.map((slot) => getComputedStyle(slot).borderColor))
  assert.deepEqual(borders, Array(6).fill('rgb(194, 57, 71)'))
  await page.keyboard.press('0')
  await failedRow.waitFor({ state: 'detached' })
  assert.equal(await otp.getAttribute('aria-invalid'), 'false')
  await page.keyboard.press('Backspace')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await pasteOTP(totp(key, 1))
  await text('验证成功')
  assert.ok(await otp.isDisabled())
  const otpCheck = page.locator('.otp-confirmed path')
  assert.equal(await otpCheck.evaluate((el) => getComputedStyle(el).animationName), 'draw-check')
  const verified = page.locator('.otp-success .otp-slot')
  await verified.evaluateAll((slots) =>
    Promise.all(slots.flatMap((slot) => slot.getAnimations().map((a) => a.finished))),
  )
  assert.deepEqual(
    await verified.evaluateAll((slots) => slots.map((slot) => getComputedStyle(slot).borderColor)),
    Array(6).fill('rgb(7, 131, 106)'),
  )
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.locator('.trend canvas').waitFor()
  await nav('密钥与数据保护')
  await text('挑战签名 v1')
  const months = page.getByLabel('月度验证日志（个月）')
  const originalMonths = await months.inputValue()
  const editedMonths = originalMonths === '2' ? '3' : '2'
  await months.fill(editedMonths)
  await click('立即校验')
  await text('完整')
  assert.equal(await months.inputValue(), editedMonths)
  await avatar.click()
  await menuItem('设置').click()
  await click('继续编辑')
  await page.waitForURL((url) => url.hash === '#protection')
  assert.equal(await months.inputValue(), editedMonths)
  await months.fill(originalMonths)
  await nav('数据总览')
  await page.locator('.trend canvas').waitFor()
  await nav('密钥与数据保护')
  await text('挑战签名 v1')
  await snap('protection')
  await mobile()
  await snap('protection-mobile')
  await desktop()
  await click('轮换内部密钥')
  await page.getByLabel('密钥用途').selectOption('archive')
  await enterRecoveryCode()
  await page.waitForTimeout(Math.max(0, firstMFA + 31000 - Date.now()))
  await click('确认轮换内部密钥')
  await text('备份加密 v2')
  await nav('备份与恢复')
  await text('恢复前自动保护')
  await nav('数据总览')
  await page.locator('.trend canvas').waitFor()
  await snap('dashboard-live')
  console.log(
    'PASS backup scheduling, snapshot, preview, MFA restore, session invalidation and fresh login',
  )
  const trust = page.getByRole('switch', { name: '信任此设备 30 天' })
  async function signOut() {
    await avatar.click()
    await menuItem('退出登录').click()
    await text('登录控制台')
  }
  await signOut()
  assert.equal(await trust.getAttribute('type'), 'checkbox')
  assert.equal(await trust.isChecked(), false)
  await page.getByPlaceholder('输入管理员账号').fill('admin')
  await passwordField.fill(password)
  await page.getByText('信任此设备 30 天', { exact: true }).click()
  assert.ok(await trust.isChecked())
  await otp.waitFor()
  await click('使用恢复码')
  await page.getByLabel('一次性恢复码', { exact: true }).fill(codes.pop())
  await click('登录')
  await page.locator('.trend canvas').waitFor()
  await signOut()
  await page.reload()
  await page.getByPlaceholder('输入管理员账号').fill('admin')
  await otp.waitFor({ state: 'detached' })
  assert.ok(await trust.isChecked())
  await trust.press('Space')
  await otp.waitFor()
  await trust.press('Space')
  await otp.waitFor({ state: 'detached' })
  await passwordField.fill(password)
  await click('登录')
  await page.locator('.trend canvas').waitFor()
  await nav('安全中心')
  await text('密码与可信设备')
  // Use real settings endpoints, with the updater disconnected. No external
  // network request or proxy service is needed to save a transport.
  await nav('自动更新')
  await acceleration.check()
  await page.getByRole('radio', { name: 'HTTPS 加速前缀' }).check()
  await proxyURL.fill('https://mirror.example.com/git/')
  await nav('数据总览')
  await click('继续编辑')
  await page.waitForURL((url) => url.hash === '#updates')
  assert.equal(await proxyURL.inputValue(), 'https://mirror.example.com/git/')
  await proxyURL.evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await snap('github-proxy')
  await mobile()
  await proxyURL.evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await snap('github-proxy-mobile')
  await desktop()
  await click('保存加速设置')
  await click('确认保存')
  await text('GitHub 加速设置已保存')
  await page.reload()
  assert.ok(await acceleration.isChecked())
  assert.ok(await page.getByRole('radio', { name: 'HTTPS 加速前缀' }).isChecked())
  assert.equal(await proxyURL.inputValue(), 'https://mirror.example.com/git')
  assert.equal(await updateSwitch.isChecked(), false)
  await acceleration.uncheck()
  await click('保存加速设置')
  await click('确认保存')
  await text('GitHub 加速设置已保存')
  await page.reload()
  assert.equal(await acceleration.isChecked(), false)
  assert.equal(await proxyURL.count(), 0)
  console.log('PASS GitHub proxy opt-in, confirmation, draft protection, persistence and reset')
  await nav('安全中心')
  await text('密码与可信设备')
  const cdn = page.getByRole('region', { name: 'CDN 与真实 IP' })
  const cdnSwitch = cdn.getByRole('switch', { name: '启用 IP 透传' })
  const saveCDN = button('保存 CDN 设置')
  assert.equal(await cdnSwitch.isChecked(), false)
  await cdn.getByText('启用 IP 透传').click()
  assert.ok(await cdnSwitch.isChecked())
  const proxyList = cdn.getByLabel('可信代理 IP 或 CIDR 网段')
  await proxyList.fill('0.0.0.0/0')
  await cdn.getByText(/不能信任全部地址/).waitFor()
  assert.ok(await saveCDN.isDisabled())
  await proxyList.fill('127.0.0.1')
  await cdn.getByText('CF-Connecting-IP', { exact: true }).click()
  await cdn.getByText(/当前代理未提供有效/).waitFor()
  assert.ok(await saveCDN.isDisabled())
  await page.setExtraHTTPHeaders({ 'X-Visitor-IP': '198.51.100.23' })
  await cdn.getByRole('radio', { name: '自定义' }).check()
  await cdn.getByLabel('自定义请求头名称').fill('X-Visitor-IP')
  await cdn.getByText('来自可信代理，使用透传 IP').waitFor()
  assert.equal(await cdn.locator('dd').last().innerText(), '198.51.100.23')
  assert.equal(await cdn.getByRole('radio', { checked: true }).count(), 1)
  assert.equal(
    await cdn.getByRole('radio', { checked: true }).evaluate((el) => getComputedStyle(el).borderRadius),
    '50%',
  )
  await nav('数据总览')
  await click('继续编辑')
  await page.waitForURL((url) => url.hash === '#security')
  assert.equal(await cdn.getByLabel('自定义请求头名称').inputValue(), 'X-Visitor-IP')
  await cdn.evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await snap('security-cdn')
  await mobile()
  await cdn.evaluate((el) => el.scrollIntoView({ block: 'start' }))
  await snap('security-cdn-mobile')
  await desktop()
  await saveCDN.click()
  await click('确认保存 CDN 设置')
  await cdn.getByText('当前生效 IP · 198.51.100.23').waitFor()
  await page.reload()
  await cdn.getByText('当前生效 IP · 198.51.100.23').waitFor()
  assert.ok(await cdnSwitch.isChecked())
  assert.equal(await cdn.getByLabel('自定义请求头名称').inputValue(), 'X-Visitor-IP')
  await page.setExtraHTTPHeaders({ 'X-Visitor-IP': '198.51.100.24' })
  await click('重新识别')
  await cdn.getByText('当前生效 IP · 198.51.100.24').waitFor()
  await cdnSwitch.uncheck()
  await cdn.getByText('已关闭，使用连接 IP').waitFor()
  await saveCDN.click()
  await click('确认保存 CDN 设置')
  await cdn.getByText('当前生效 IP · 127.0.0.1').waitFor()
  await page.setExtraHTTPHeaders({})
  console.log('PASS CDN settings, invalid proxy protection, live preview, save, reload and disable')
  await click('保存安全设置')
  assert.equal(await dialog.locator('.otp-field').count(), 0)
  await click('确认保存安全设置')
  await dialog.waitFor({ state: 'detached' })
  await click('取消信任')
  await click('确认取消设备信任')
  await text('暂无可信设备。')
  await click('保存安全设置')
  await adminOTP.waitFor()
  await click('取消')
  await signOut()
  await page.getByPlaceholder('输入管理员账号').fill('admin')
  await otp.waitFor()
  assert.equal(await trust.isChecked(), false)
  console.log('PASS opt-in, trusted password login, sensitive operation and device revocation')
  assert.deepEqual(errors, [])
} catch (e) {
  // Avoid persisting credentials or enrollment QR codes on failure.
  if (screen) {
    const heading = await screen
      .locator('h1')
      .first()
      .textContent({ timeout: 1000 })
      .catch(() => '')
    const notice = await screen
      .locator('.notice.danger')
      .allTextContents()
      .catch(() => [])
    console.error('Page:', heading, 'messages:', notice, 'browser errors:', errors)
  }
  throw e
} finally {
  await browser?.close()
  local?.close()
  if (child.exitCode === null && child.signalCode === null) {
    const ended = once(child, 'exit')
    child.kill()
    await ended
  }
  if ((await realpath(temp)) === temp && temp.startsWith(join(root, 'test-')))
    await rm(temp, { recursive: true, force: true, maxRetries: 3 })
}
