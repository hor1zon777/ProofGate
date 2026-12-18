<script setup lang="ts">
import { VERSION } from './version'
import { computed, ref, onBeforeUnmount, onMounted, nextTick, watch } from 'vue'
import {
  ArrowUpRight,
  ArrowRight,
  Check,
  ChevronRight,
  Info,
  Moon,
  Sun,
  RotateCcw,
  Terminal,
  Trash2,
  LoaderCircle,
  RefreshCw,
  BadgeCheck,
  ShieldCheck,
  CodeXml,
  Monitor,
  CircleAlert,
} from '@lucide/vue'
import Guide from './Guide.vue'
import type { Widget, Update } from './protocol'

const guide = ref(location.hash === '#guide')
const origin = location.origin
const host = ref<HTMLDivElement>()
const modes = { click: '点击验证', auto: '自动验证', managed: '托管', invisible: '无感', button: '按钮' }
const mode = ref<keyof typeof modes>('click')
const lang = ref<'zh-CN' | 'en'>('zh-CN')
const compact = ref(false)
const trigger = ref<HTMLButtonElement>()
const phase = ref<Update['phase']>('ready')
const auto = computed(() => mode.value !== 'click'),
  dark = ref(false),
  stage = ref(0),
  complete = ref(false),
  checking = ref(false)
const timings = ref<(number | null)[]>([null, null, null, null])
const error = ref(''),
  tokenReady = ref(false)
const logview = ref<HTMLElement>()
const logs = ref<{ id: number; at: string; type: string; text: string }[]>([])
let logId = 0
const steps = [
  ['签发挑战', '服务端生成带签名的计算任务'],
  ['计算工作量证明', '浏览器在独立线程中求解'],
  ['获取验证票据', '服务端验算，返回一次性票据'],
  ['业务端复验', '核销票据，确认本次操作'],
]
let widget: Widget | undefined,
  started = 0,
  action = 0,
  clock = 0
const elapsed = computed(() => timings.value.reduce<number>((a, b) => a + (b || 0), 0))
const running = computed(() => checking.value || ['issuing', 'working', 'solving'].includes(phase.value))
const status = computed(() => {
  if (error.value) return '未通过'
  if (complete.value) return '验证通过'
  if (phase.value === 'paused') return '已暂停'
  if (phase.value === 'confirm') return '等待确认'
  if (phase.value === 'cancelled') return '已取消'
  if (running.value) return '验证中'
  return tokenReady.value ? '等待提交' : '等待验证'
})
const hint = computed(() => {
  if (checking.value) return '正在进行服务端复验…'
  if (phase.value === 'confirm') return '请在验证框中确认，继续完成计算。'
  if (phase.value === 'paused') return '计算已暂停，返回页面后自动继续。'
  if (running.value) return '正在验证，请稍候…'
  if (tokenReady.value) return '计算已完成，点击「提交验证」核销票据。'
  if (mode.value === 'button') return '点击「验证并提交」启动计算。'
  if (phase.value === 'cancelled' || !auto.value) return '点击预览中的验证框，开始本机计算。'
  return '组件会自动开始计算并提交验证。'
})
function log(type: string, text: string) {
  logs.value.push({
    id: ++logId,
    at: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
    type,
    text,
  })
  if (logs.value.length > 60) logs.value.shift()
  void nextTick(() => {
    if (logview.value) logview.value.scrollTop = logview.value.scrollHeight
  })
}
function init() {
  action++
  widget?.destroy()
  error.value = ''
  phase.value = 'ready'
  stage.value = 0
  complete.value = checking.value = tokenReady.value = false
  timings.value = [null, null, null, null]
  if (!host.value || guide.value) return
  widget = window.ProofGate.render(host.value, {
    site: 'local_demo',
    challenge: '/demo/challenge',
    mode: mode.value,
    trigger: trigger.value,
    language: lang.value,
    size: compact.value ? 'compact' : 'normal',
    theme: dark.value ? 'dark' : 'light',
    onState: update,
    onSuccess() {
      tokenReady.value = true
      if (auto.value) void submit()
    },
  })
}
function update(e: Update) {
  const ms = Math.round(performance.now() - clock)
  clock = performance.now()
  phase.value = e.phase
  switch (e.phase) {
    case 'confirm':
      log('INFO', '当前操作需要点击确认。')
      break
    case 'ready':
      break
    case 'issuing':
      stage.value = 1
      error.value = ''
      tokenReady.value = false
      started = performance.now()
      timings.value = [null, null, null, null]
      log('POST', '/demo/challenge  ·  请求工作量证明挑战')
      break
    case 'working':
      stage.value = 2
      timings.value[0] ??= ms
      log('200', '已签发挑战  ' + e.id?.slice(0, 10) + '…  ·  ' + e.algorithm)
      break
    case 'paused':
      log('INFO', '切到后台，计算已暂停')
      break
    case 'cancelled':
      stage.value = 0
      timings.value = [null, null, null, null]
      log('INFO', '计算已取消')
      break
    case 'solving':
      stage.value = 3
      timings.value[1] = e.ms ?? ms
      log('PoW', '计算完成  ·  ' + timings.value[1] + ' ms')
      break
    case 'solved':
      stage.value = 4
      timings.value[2] = ms
      log('200', '已收到一次性票据  ·  ' + Math.round(performance.now() - started) + ' ms')
      break
    case 'expired':
      if (!complete.value) {
        tokenReady.value = false
        stage.value = 0
        error.value = '票据已过期，请重新验证'
        log('INFO', error.value)
      }
      break
    case 'error':
      error.value = e.message || '验证失败'
      tokenReady.value = false
      log('ERROR', error.value)
      break
  }
}
async function submit() {
  if (complete.value) {
    init()
    return
  }
  if (!tokenReady.value || checking.value) return
  checking.value = true
  const seq = action
  const start = performance.now()
  log('POST', '/demo/submit  ·  正在进行服务端复验')
  try {
    const r = await fetch('/demo/submit', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Pow-Request': '1' },
      body: JSON.stringify({ token: widget?.getToken() }),
      signal: AbortSignal.timeout(10000),
    })
    const body = await r.json()
    if (seq !== action) return
    if (!r.ok || !body.success) throw new Error(body.message || '服务端复验失败')
    complete.value = true
    stage.value = 5
    timings.value[3] = Math.round(performance.now() - start)
    log('200', '业务端复验通过  ·  票据已核销')
  } catch (e) {
    if (seq !== action) return
    error.value = e instanceof Error ? e.message : '复验失败，请重新验证'
    tokenReady.value = false
    log('ERROR', error.value)
  } finally {
    if (seq === action) checking.value = false
  }
}
watch([dark, mode, lang, compact], init, { flush: 'post' })
function reset() {
  log('INFO', '已重置验证组件')
  init()
}
async function tab() {
  guide.value = location.hash === '#guide'
  await nextTick()
  init()
}
onMounted(async () => {
  window.addEventListener('hashchange', tab)
  try {
    const res = await fetch('/v1/appearance/local_demo', { credentials: 'omit' })
    if (res.ok && action === 0 && (await res.json()).size === 'compact') {
      compact.value = true
      return
    }
  } catch {
    /* keep the standard preview if preferences are unavailable */
  }
  if (action !== 0) return
  log('INFO', '验证组件已就绪，等待发起验证')
  init()
})
onBeforeUnmount(() => {
  widget?.destroy()
  window.removeEventListener('hashchange', tab)
})
</script>

<template>
  <header class="demo-nav">
    <div class="demo-width spread">
      <div class="row">
        <a href="#" class="brand">
          <img src="/mark.svg" alt="" />
          ProofGate
        </a>
        <nav aria-label="演示导航">
          <a href="#" :aria-current="!guide ? 'page' : undefined">在线演示</a>
          <a href="#guide" :aria-current="guide ? 'page' : undefined">接入指南</a>
        </nav>
      </div>
      <a class="btn primary" href="/admin">
        管理控制台
        <ArrowUpRight />
      </a>
    </div>
  </header>
  <main class="demo-width playground" :key="String(guide)">
    <template v-if="!guide">
      <div class="welcome spread">
        <div>
          <h1>验证体验</h1>
          <p>体验工作量证明（PoW）验证码，实时查看从签发挑战到业务复验的全过程。</p>
        </div>
        <span class="service">
          <span class="dot"></span>
          本地体验站
        </span>
      </div>
      <div class="workspace">
        <section class="card preview">
          <div class="card-head">
            <h2 class="row">
              <Monitor />
              组件预览
            </h2>
            <div class="row">
              <div class="segment themes" role="group" aria-label="预览主题">
                <button
                  title="浅色主题"
                  aria-label="浅色主题"
                  :aria-pressed="!dark"
                  :class="{ on: !dark }"
                  @click="dark = false"
                >
                  <Sun />
                </button>
                <button
                  title="深色主题"
                  aria-label="深色主题"
                  :aria-pressed="dark"
                  :class="{ on: dark }"
                  @click="dark = true"
                >
                  <Moon />
                </button>
              </div>
              <button class="icon-btn flat" aria-label="重置组件" title="重置组件" @click="reset">
                <RotateCcw />
              </button>
            </div>
          </div>
          <div class="stage preview-mat" :class="{ dark }">
            <div class="demo-box" :class="{ compact }">
              <div ref="host" class="iframe-host"></div>
              <button v-show="error && !tokenReady" class="btn big primary" @click="reset">
                重新验证
                <RefreshCw />
              </button>
              <button
                v-show="!(error && !tokenReady)"
                type="button"
                ref="trigger"
                class="btn big primary"
                :disabled="!complete && (checking || (!tokenReady && (mode !== 'button' || stage > 0)))"
                @click="submit"
              >
                <template v-if="complete">
                  再试一次
                  <RefreshCw />
                </template>
                <template v-else-if="checking">
                  复验中
                  <LoaderCircle class="spin" />
                </template>
                <template v-else>
                  {{ mode === 'button' ? '验证并提交' : '提交验证' }}
                  <ArrowRight />
                </template>
              </button>
            </div>
          </div>
          <div class="demo-footer stack">
            <div class="spread wrap">
              <span>交互方式</span>
              <div class="segment modes" role="group" aria-label="交互方式">
                <button
                  v-for="(label, k) in modes"
                  :key="k"
                  :aria-pressed="mode === k"
                  :class="{ on: mode === k }"
                  @click="mode = k"
                >
                  {{ label }}
                </button>
              </div>
            </div>
            <div class="spread wrap">
              <span>显示选项</span>
              <div class="row">
                <label class="check-line">
                  <input type="checkbox" v-model="compact" />
                  紧凑
                </label>
                <select v-model="lang" aria-label="组件语言">
                  <option value="zh-CN">简体中文</option>
                  <option value="en">English</option>
                </select>
              </div>
            </div>
          </div>
        </section>
        <section class="card flow">
          <div class="card-head">
            <h2 class="row">
              <ShieldCheck />
              验证流程
            </h2>
            <span :class="['pill', error ? 'danger' : complete ? 'good' : stage ? 'blue' : '']">
              <span class="dot"></span>
              {{ status }}
            </span>
          </div>
          <ol>
            <li
              v-for="(s, i) in steps"
              :key="i"
              :aria-current="(stage || 1) === i + 1 ? 'step' : undefined"
              :class="{ done: stage > i + 1, failed: error && (stage || 1) === i + 1 }"
            >
              <span class="step-marker">
                <Check v-if="stage > i + 1" />
                <LoaderCircle class="spin" v-else-if="running && stage === i + 1" />
                <template v-else>{{ i + 1 }}</template>
              </span>
              <div>
                <b>{{ s[0] }}</b>
                <p>{{ s[1] }}</p>
              </div>
              <span class="mono time" :class="{ measured: timings[i] !== null }">
                {{ timings[i] !== null ? timings[i] + ' ms' : '—' }}
              </span>
            </li>
          </ol>
          <div class="flow-result" aria-live="polite">
            <div v-if="error" class="notice danger">
              <CircleAlert />
              {{ error }}
            </div>
            <div v-else-if="complete" class="notice good">
              <BadgeCheck />
              验证成功，处理总耗时 {{ elapsed }} ms
            </div>
            <div v-else class="notice">
              <Info />
              {{ hint }}
            </div>
          </div>
        </section>
      </div>
      <section class="terminal">
        <div class="spread">
          <h2 class="row">
            <Terminal />
            运行日志
          </h2>
          <button class="row" @click="logs = []" :disabled="!logs.length">
            <Trash2 />
            清空
          </button>
        </div>
        <div ref="logview" class="log-view" aria-live="polite">
          <p v-if="!logs.length">暂无日志</p>
          <div v-for="entry in logs" :key="entry.id" class="log-row">
            <span class="mono">{{ entry.at }}</span>
            <strong class="mono" :data-type="entry.type">{{ entry.type }}</strong>
            <span>{{ entry.text }}</span>
          </div>
        </div>
      </section>
      <div class="demo-bottom spread">
        <span>
          ProofGate
          <span class="version">{{ VERSION }}</span>
        </span>
        <a class="row" href="#guide">
          <CodeXml />
          接入到我的网站
          <ChevronRight />
        </a>
      </div>
    </template>
    <template v-else>
      <div class="welcome">
        <h1>接入指南</h1>
        <p>只需在业务端接入挑战签发和票据复验，浏览器计算由组件完成。</p>
      </div>
      <div class="card guide-page"><Guide :origin="origin" /></div>
    </template>
  </main>
</template>
<style>
@import './select.css' (pointer: fine);

.demo-nav {
  border-bottom: 1px solid var(--line);
  background: var(--surface);
}
.demo-width {
  max-width: 1168px;
  margin: auto;
  padding: 0 28px;
}
.demo-nav > .spread {
  height: 70px;
}
.demo-nav nav {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-left: 36px;
}
.demo-nav nav a {
  padding: 6px 14px;
  border-radius: 999px;
  font-weight: 500;
  color: var(--gray);
  transition:
    color var(--fast),
    background-color var(--fast);
  white-space: nowrap;
}
.demo-nav nav a:hover {
  text-decoration: none;
  color: var(--text);
}
.demo-nav nav a[aria-current] {
  background: var(--inset);
  color: var(--fg);
  font-weight: 600;
}
.demo-nav .btn {
  border-radius: 999px;
}
.playground {
  padding-top: 36px;
  padding-bottom: 32px;
  animation: rise var(--settle) var(--ease-out);
}
.welcome {
  margin-bottom: 26px;
}
.welcome h1 {
  font-size: 28px;
  letter-spacing: -0.04em;
  margin-bottom: 6px;
}
.welcome p {
  font-size: 14px;
  line-height: 1.7;
}
.service {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  color: var(--dim);
  white-space: nowrap;
}
.service .dot {
  width: 10px;
  height: 10px;
  color: #10b981;
}
.workspace {
  display: grid;
  grid-template-columns: 1.45fr 1fr;
  gap: 22px;
  margin-bottom: 22px;
}
.workspace > section {
  display: flex;
  flex-direction: column;
}
.workspace .card-head {
  height: 66px;
  border-bottom: 1px solid var(--line);
  padding: 0 23px;
}
.workspace .card-head h2 svg {
  color: var(--dim);
  width: 18px;
  height: 18px;
}
.themes button {
  width: 38px;
  padding: 0;
}
.preview .card-head > .row {
  gap: 12px;
}
.stage {
  flex: 1;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  place-items: center;
  position: relative;
  padding: 40px 20px;
  min-height: 280px;
}
.demo-box {
  width: min(330px, 100%);
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 17px;
  justify-self: center;
}
.demo-box .btn {
  width: 100%;
  gap: 10px;
}
.demo-box .btn:disabled {
  opacity: 1;
  background: #e2e8f0;
  color: #64748b;
}
.dark .demo-box .btn:disabled {
  background: #303135;
  color: #9ca3af;
}
.iframe-host:has(iframe:not([aria-hidden='true'])) {
  border-radius: 14px;
  box-shadow: var(--shadow);
}
.iframe-host iframe {
  animation: appear var(--fast) ease-out;
}
.demo-box.compact {
  width: min(258px, 100%);
}
.demo-footer .check-line {
  display: flex;
  align-items: center;
  gap: 7px;
}
.demo-footer select {
  height: 30px;
  font-size: 12px;
}
.demo-footer.stack {
  gap: 10px;
}
.demo-footer .modes {
  max-width: 100%;
}
.demo-footer .modes button {
  padding-inline: clamp(6px, 1vw, 11px);
}
.demo-footer {
  border-top: 1px solid var(--line);
  padding: 16px 23px;
  font-size: 13px;
  color: var(--dim);
}
.flow ol {
  list-style: none;
  display: grid;
  gap: 24px;
  padding: 22px 24px;
  flex: 1;
}
.flow .pill {
  transition:
    color var(--fast),
    background-color var(--fast);
}
.flow li {
  display: flex;
  gap: 15px;
  position: relative;
  align-items: flex-start;
}
.flow li:not(:last-child)::before,
.flow li:not(:last-child)::after {
  content: '';
  position: absolute;
  top: 33px;
  bottom: -18px;
  left: 13px;
  width: 2px;
  background: var(--line);
}
.flow li:not(:last-child)::after {
  background: var(--ring);
  transform-origin: top;
  transform: scaleY(0);
  transition: transform var(--settle) var(--ease-out);
}
.flow li.done:not(:last-child)::after {
  transform: scaleY(1);
}
.flow li.failed .step-marker {
  background: var(--bad-bg);
  border-color: var(--bad);
  box-shadow: 0 0 0 4px var(--bad-bg);
  color: var(--bad);
}
.flow li:not([aria-current], .done) b {
  color: var(--gray);
  font-weight: 500;
}
.flow li b {
  font-size: 14px;
}
.flow li p {
  font-size: 12px;
  margin-top: 3px;
}
.flow li .time {
  margin-left: auto;
  color: var(--gray);
  font-size: 12px;
  margin-top: 4px;
  white-space: nowrap;
}
.flow li .time.measured {
  color: var(--dim);
  animation: rise var(--settle) var(--ease-out);
}
.flow-result {
  padding: 0 23px 20px;
}
.flow-result .notice {
  padding: 10px 12px;
}
.terminal {
  border-radius: var(--card-radius);
  color: #f8fafc;
  background: #0f172a;
  overflow: hidden;
  border: 1px solid #ffffff1a;
  box-shadow: var(--shadow);
}
.terminal > .spread {
  padding: 14px 22px;
  border-bottom: 1px solid #ffffff1a;
}
.terminal h2 {
  font-size: 14px;
  gap: 9px;
}
.terminal h2 svg {
  color: #94a3b8;
}
.terminal button {
  color: #cbd5e1;
  gap: 6px;
  font-size: 12px;
  transition:
    color var(--fast),
    opacity var(--fast);
}
.terminal button svg {
  width: 14px;
  height: 14px;
}
.terminal button:hover {
  color: white;
}
.log-view {
  margin-block: 12px;
  padding-inline: 22px;
  height: 112px;
  overflow: auto;
  scrollbar-color: #40506a transparent;
  font-size: 13px;
}
.log-view p {
  color: #94a3b8;
}
.log-row {
  animation: appear var(--fast) ease-out;
  display: grid;
  gap: 16px;
  grid-template-columns: 64px 49px minmax(0, 1fr);
  overflow-wrap: anywhere;
  line-height: 28px;
  color: #e2e8f0;
}
.log-row .mono:first-child {
  color: #94a3b8;
}
.log-row strong {
  font-size: 12px;
  color: #60a5fa;
  letter-spacing: 0.02em;
}
.log-row strong[data-type='200'],
.log-row strong[data-type='PoW'] {
  color: #6ee7b7;
}
.log-row strong[data-type='ERROR'] {
  color: #fda4af;
}
.demo-bottom {
  padding: 20px 1px 0;
  font-size: 12px;
  color: var(--gray);
}
.demo-bottom .version {
  margin-left: 5px;
}
.demo-bottom a {
  font-size: 13px;
  gap: 6px;
}
.guide-page {
  padding: 28px;
}
@media (max-width: 860px) {
  .workspace {
    grid-template-columns: 1fr 1fr;
  }
  .flow ol {
    padding: 20px;
  }
  .demo-width {
    padding-inline: 20px;
  }
  .flow li {
    gap: 10px;
  }
  .flow-result {
    padding: 0 18px 18px;
  }
}
@media (max-width: 760px) {
  .workspace {
    grid-template-columns: 100%;
  }
  .demo-nav nav {
    margin-left: 22px;
  }
  .demo-width {
    padding-inline: 16px;
  }
  .playground {
    padding-top: 24px;
  }
  .service {
    display: none;
  }
  .welcome {
    margin-bottom: 18px;
  }
  .welcome h1 {
    font-size: 24px;
  }
  .welcome p {
    font-size: 13px;
  }
  .stage {
    min-height: 240px;
    padding: 32px 14px;
  }
  .workspace .card-head {
    padding: 0 16px;
    height: 58px;
  }
  .demo-footer {
    padding: 13px 16px;
  }
  .guide-page {
    padding: 18px;
  }
  .log-view {
    padding-inline: 15px;
    font-size: 12px;
  }
  .log-row {
    grid-template-columns: 56px 38px minmax(0, 1fr);
    gap: 10px;
  }
}
@media (max-width: 570px) {
  .demo-nav > .spread {
    height: 101px;
    position: relative;
    padding-bottom: 42px;
  }
  .demo-nav nav {
    position: absolute;
    bottom: 0;
    left: 0;
    height: 42px;
    margin-left: 16px;
    font-size: 13px;
  }
  .demo-footer .modes {
    display: flex;
    width: 100%;
  }
  .demo-footer .modes button {
    flex: 1;
    padding-inline: 3px;
    font-size: 12px;
  }
  .demo-nav .btn {
    font-size: 12px;
    min-height: 33px;
  }
}
</style>
