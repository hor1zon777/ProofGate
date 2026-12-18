<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  CalendarClock,
  CloudDownload,
  CircleCheck,
  CircleAlert,
  RefreshCw,
  ScrollText,
  ArrowUpCircle,
  Undo2,
  Network,
} from '@lucide/vue'
import { VERSION } from './version'
import changelog from '../CHANGELOG.md?raw'
import { api, errorText, notify } from './app'
import { usePageForm } from './pageChanges'
import LoadingStatus from './LoadingStatus.vue'
import OTP from './OTP.vue'
import Modal from './Modal.vue'
import UpdateProgress from './UpdateProgress.vue'
import UpdateHistory from './UpdateHistory.vue'
import SectionTabs from './SectionTabs.vue'

type Plan = { enabled: boolean; time: string }
type GitHubProxy = { mode: 'forward' | 'prefix'; url: string }
type Status = {
  events?: { at: number; code: string }[] | null
  online: boolean
  current?: string
  previous?: { id: string; before: string; after: string; snapshot: number } | null
  plan: Plan & {
    githubProxy?: GitHubProxy
    next: number
    last: number
    result: string
    kind?: string
    mode?: 'program' | 'snapshot'
    latest?: string
    revision?: string
    notes?: string
  }
}
const results: Record<string, string> = {
  queued: '等待更新服务',
  available: '有新版本',
  manual: '需手动部署',
  changed: '目标版本已变化',
  running: '正在检查或升级',
  current: '无需升级',
  updated: '升级成功',
  rolledback: '已回滚到旧版',
  failed: '检查或升级失败',
  blocked: '升级暂停，需人工处理',
  missed: '已错过检查时间',
}
const clock = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})
const status = ref<Status>()
const rollbackMode = ref<'program' | 'snapshot'>('program')
const compatibilityFailed = computed(
  () =>
    status.value?.plan.mode === 'program' &&
    status.value?.events?.some((e) => e.code === 'schema_error' || e.code === 'compat_error'),
)
const tab = ref<'overview' | 'history'>('overview')
const tabs = { overview: '版本与计划', history: '升级历史' }
const snapshotDate = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const form = usePageForm<Plan>()
const { values: plan } = form
const proxyForm = usePageForm<GitHubProxy & { enabled: boolean }>()
const { values: proxy, changed: proxyChanged } = proxyForm
function loadProxy(saved?: GitHubProxy) {
  proxyForm.load({ enabled: !!saved, mode: saved?.mode ?? 'forward', url: saved?.url ?? '' })
}
function resetProxy() {
  proxyForm.markSaved()
  loadProxy(status.value?.plan.githubProxy)
}
const invalidProxy = computed(() => {
  const value = proxy.value
  if (!value?.enabled || !value.url) return false
  if (/[\s@?#%\\]/.test(value.url)) return true
  return value.mode === 'prefix'
    ? !/^https:\/\/[^/]+(?:\/[A-Za-z0-9_-][A-Za-z0-9._-]*)*\/?$/i.test(value.url)
    : !/^(?:https?|socks5h):\/\/[^/]+\/?$/i.test(value.url)
})
defineExpose({ leave: () => (proxyChanged.value ? proxyForm.leave() : form.leave()) })
const changed = computed(
  () => plan.value?.enabled !== status.value?.plan.enabled || plan.value?.time !== status.value?.plan.time,
)
const running = computed(() => ['queued', 'running'].includes(status.value?.plan.result || ''))
const current = computed(() => status.value?.current || VERSION)
const available = computed(() => status.value?.plan.result === 'available' && !!status.value.plan.revision)
const summary = computed(() => {
  const p = status.value?.plan
  if (p?.result === 'failed' && compatibilityFailed.value) return '兼容性检查未通过'
  if (p?.kind === 'rollback' && p.result === 'running') return '正在回滚'
  if (p?.kind === 'rollback' && p.result === 'failed') return '回滚失败'
  if (p?.result === 'running' && status.value?.events?.some((e) => e.code === 'rollback')) return '正在回滚'
  if (p?.result === 'running')
    return p.kind === 'check' ? '正在检查更新' : p.kind === 'upgrade' ? '正在升级' : '正在检查或升级'
  return results[p?.result || ''] || '尚未检查'
})
const notes = computed(() => {
  const release = status.value?.plan
  const tag = release?.latest || current.value
  const local = changelog.split(/^##\s+/m).find((section) => section.split(/\s/, 1)[0] === tag)
  const text = release?.notes || local?.split('\n').slice(1).join('\n') || ''
  return text
    .split(/\r?\n/)
    .map((line) => line.replace(/^[-*]\s+/, '').trim())
    .filter(Boolean)
})
const unavailable = computed(
  () => !status.value?.online || running.value || busy.value || status.value.plan.result === 'blocked',
)
const error = ref(''),
  problem = ref(''),
  confirming = ref<'' | 'schedule' | 'upgrade' | 'rollback' | 'proxy'>(''),
  busy = ref(false),
  code = ref('')
const dialog = ref<InstanceType<typeof Modal>>()
const otp = ref<InstanceType<typeof OTP>>()
let timer = 0,
  alive = true,
  revision = 0
function scheduleRefresh() {
  if (!alive) return
  clearTimeout(timer)
  timer = window.setTimeout(
    () => {
      if (!document.hidden) void refresh()
      else scheduleRefresh()
    },
    running.value ? 1000 : 10000,
  )
}
async function refresh() {
  if (busy.value || confirming.value) {
    scheduleRefresh()
    return
  }
  const id = ++revision
  try {
    const data = await api<Status>('updates')
    if (id !== revision) return
    status.value = data
    form.load({ enabled: data.plan.enabled, time: data.plan.time })
    loadProxy(data.plan.githubProxy)
    problem.value = ''
  } catch (e) {
    if (id === revision) problem.value = errorText(e)
  } finally {
    if (id === revision) scheduleRefresh()
  }
}
onMounted(refresh)
onBeforeUnmount(() => {
  alive = false
  revision++
  clearTimeout(timer)
})
async function check() {
  if (unavailable.value || proxyChanged.value) return
  busy.value = true
  revision++
  try {
    status.value = await api<Status>('updates/check', {})
    problem.value = ''
  } catch (e) {
    problem.value = errorText(e)
  } finally {
    busy.value = false
    scheduleRefresh()
  }
}
function reload() {
  location.reload()
}
function closeDialog() {
  confirming.value = ''
  code.value = ''
  scheduleRefresh()
}
function confirm(action: 'schedule' | 'upgrade' | 'rollback' | 'proxy') {
  if (action === 'rollback' && (!status.value?.previous || unavailable.value || changed.value)) return
  if (action === 'upgrade' && (!available.value || unavailable.value || proxyChanged.value)) return
  revision++
  rollbackMode.value = 'program'
  code.value = error.value = ''
  confirming.value = action
}
async function save() {
  if (busy.value || !plan.value || !status.value) return
  const upgrade = confirming.value === 'upgrade'
  const rollback = confirming.value === 'rollback'
  const savingProxy = confirming.value === 'proxy'
  busy.value = true
  error.value = ''
  try {
    if (savingProxy) {
      if (!proxy.value) return
      status.value = await api<Status>('updates/proxy', {
        ...(proxy.value.enabled ? proxy.value : { enabled: false }),
        code: code.value,
      })
      resetProxy()
    } else if (rollback) {
      status.value = await api<Status>('updates/rollback', {
        source: status.value.previous?.id,
        mode: rollbackMode.value,
        code: code.value,
      })
      tab.value = 'overview'
      form.load({ enabled: false, time: status.value.plan.time })
    } else if (upgrade) {
      const { latest, revision } = status.value.plan
      status.value = await api<Status>('updates/upgrade', { tag: latest, revision, code: code.value })
    } else {
      status.value = await api<Status>('updates', { ...plan.value, code: code.value })
      form.markSaved()
    }
    problem.value = ''
    await otp.value?.showSuccess()
    await dialog.value?.close()
    if (savingProxy) notify('GitHub 加速设置已保存')
    else notify(rollback ? '已提交回滚任务' : upgrade ? '已提交升级任务' : '自动更新计划已保存')
  } catch (e) {
    otp.value?.showError(e)
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>自动更新</h1>
      <p>查看正式版本、手动升级或设置每日更新计划。</p>
    </div>
  </div>
  <div class="stack">
    <div v-if="problem && !running" class="notice danger">
      {{ problem }}
      <button class="link" @click="refresh">重试</button>
    </div>
    <LoadingStatus v-if="!status && !problem" class="empty">正在读取更新计划</LoadingStatus>
    <template v-if="status && plan">
      <SectionTabs label="更新管理" v-model="tab" :items="tabs" />
      <UpdateHistory
        v-if="tab === 'history'"
        :previous="status.previous?.id"
        :disabled="unavailable || changed"
        :result="status.plan.result"
        @rollback="confirm('rollback')"
      />
      <template v-else>
        <section class="card pad stack">
          <div class="spread wrap">
            <h2 class="row">
              <CloudDownload />
              更新状态
            </h2>
            <span class="row small">
              <CircleCheck v-if="status.online" class="online" />
              <CircleAlert v-else />
              {{ status.online ? '更新服务已连接' : running ? '等待更新服务回报' : '更新服务未连接' }}
            </span>
          </div>
          <div class="release-row">
            <div class="versions">
              <div>
                <span>当前版本</span>
                <strong>{{ current }}</strong>
              </div>
              <div>
                <span>
                  {{
                    ['changed', 'failed'].includes(status.plan.result) && status.plan.latest
                      ? '上次检测版本'
                      : '最新版本'
                  }}
                </span>
                <strong :class="{ available }">{{ status.plan.latest || '待检查' }}</strong>
              </div>
            </div>
            <div class="tools">
              <button
                v-if="status.previous && !running"
                type="button"
                class="btn"
                :disabled="unavailable || changed"
                @click="confirm('rollback')"
              >
                <Undo2 />
                一键回滚
              </button>
              <button
                type="button"
                aria-label="检查更新"
                class="btn"
                :class="{ primary: !available }"
                :disabled="unavailable || proxyChanged"
                @click="check"
              >
                <RefreshCw />
                检查更新
              </button>
              <button
                v-if="available"
                class="btn primary"
                :disabled="unavailable || proxyChanged"
                @click="confirm('upgrade')"
              >
                <ArrowUpCircle />
                一键升级
              </button>
            </div>
          </div>
          <p v-if="proxyChanged" class="notice">
            GitHub 加速设置尚未保存。请先保存或撤销修改，再检查更新。
          </p>
          <div class="stats" aria-live="polite">
            <div>
              <span>下次检查</span>
              <b>
                {{
                  !status.plan.enabled
                    ? '未开启'
                    : !status.online && !running
                      ? '等待连接'
                      : clock.format(status.plan.next * 1000)
                }}
              </b>
            </div>
            <div>
              <span>{{ status.plan.result === 'missed' ? '错过的检查时间' : '最近检查' }}</span>
              <b>{{ status.plan.last ? clock.format(status.plan.last * 1000) : '暂无记录' }}</b>
            </div>
            <div>
              <span>执行结果</span>
              <b>{{ summary }}</b>
            </div>
          </div>
          <p v-if="current !== VERSION" class="notice">
            服务版本已更改。
            <button class="link" @click="reload">刷新控制台</button>
          </p>
          <p v-if="status.plan.result === 'manual'" class="notice warn">
            部署配置或 Git 历史不支持直接升级。请检查工作区、分支和 Compose 配置。
          </p>
          <p
            v-if="status.plan.result === 'rolledback' && status.plan.kind === 'rollback'"
            class="notice warn"
          >
            已回滚到 {{ current }}。{{
              status.plan.mode === 'program' ? '已保留当前业务数据。' : '已恢复升级前的业务数据。'
            }}定时更新已关闭。
          </p>
          <p v-else-if="status.plan.result === 'rolledback'" class="notice warn">
            新版未通过启动检查，已恢复升级前的数据和旧版镜像。定时更新已关闭，请排查执行日志后再启用。
          </p>
          <p v-if="status.plan.result === 'changed'" class="notice warn">
            目标版本或提交已变化，升级已中止。请重新检查更新并核对版本。
          </p>
          <p class="notice warn" v-if="compatibilityFailed && status.plan.result === 'failed'">
            无法确认旧版兼容当前数据库，已取消回滚。当前数据未被替换，请查看执行日志。定时更新已关闭。
          </p>
          <div class="notice danger" v-else-if="['failed', 'blocked'].includes(status.plan.result)">
            请检查更新服务日志。{{
              status.plan.result === 'blocked'
                ? '请按恢复手册处理未完成的升级，后续更新已暂停。'
                : '请确认仓库、磁盘空间和服务状态。若正式版本已变化，请重新检查更新。'
            }}
          </div>
          <div v-if="!status.online && !running" class="setup stack">
            <b>连接 Docker 更新服务</b>
            <p>
              Docker Compose 默认启动更新服务。主服务已运行时，可在 Linux 服务器的 Git 部署目录单独启动
              updater。它需要访问 Docker 套接字和源码目录，请仅使用可信仓库。
            </p>
            <code>docker compose up -d --build --no-deps updater</code>
            <p>若 apk 下载超时，可在 .env 中设置 Alpine 镜像源后重新构建。</p>
            <code>PROOFGATE_ALPINE_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/alpine</code>
            <p>连接后页面会自动刷新。直接运行的二进制版本不支持容器升级。</p>
          </div>
        </section>
        <UpdateProgress
          :kind="status.plan.kind"
          :result="status.plan.result"
          :events="status.events"
          :offline="!!problem"
        />
        <form v-if="proxy" class="card pad stack" @submit.prevent="confirm('proxy')">
          <div class="spread wrap">
            <h2 class="row">
              <Network />
              GitHub 加速代理
            </h2>
            <label class="row">
              启用加速
              <input
                type="checkbox"
                role="switch"
                class="switch"
                v-model="proxy.enabled"
                :disabled="busy || running"
              />
            </label>
          </div>
          <p class="small">
            用于手动检查、一键升级和定时更新。仅影响更新服务访问 GitHub，不改变仓库地址、Docker
            或依赖镜像源。
          </p>
          <fieldset v-if="proxy.enabled" class="proxy-options stack" :disabled="busy || running">
            <legend>加速方式</legend>
            <div class="tools">
              <label class="check-line">
                <input type="radio" name="github-proxy-mode" value="forward" v-model="proxy.mode" />
                正向代理
              </label>
              <label class="check-line">
                <input type="radio" name="github-proxy-mode" value="prefix" v-model="proxy.mode" />
                HTTPS 加速前缀
              </label>
            </div>
            <label class="field">
              代理地址
              <input
                type="url"
                v-model.trim="proxy.url"
                :aria-invalid="invalidProxy"
                maxlength="384"
                autocomplete="off"
                required
                :placeholder="
                  proxy.mode === 'forward' ? 'http://proxy.example.com:7890' : 'https://mirror.example.com/'
                "
              />
            </label>
            <p v-if="invalidProxy" class="notice danger">
              请检查代理协议和地址，移除账号、密码、查询参数和片段。
            </p>
            <p v-if="proxy.mode === 'forward'" class="small">
              支持 HTTP、HTTPS 或 SOCKS5H，查询标签和下载源码都走代理。请填写 updater 容器能访问的地址。
            </p>
            <p v-else class="small">
              填写支持 Git 拉取的 HTTPS 前缀，系统自动拼接完整仓库地址。标签仍从 GitHub
              直连获取，用于核对下载内容。
            </p>
            <p class="small">只使用可信代理。请勿填写账号、密码或令牌。代理失败时停止本次更新。</p>
          </fieldset>
          <div class="tools">
            <button
              type="submit"
              class="btn primary"
              :disabled="
                busy || running || !proxyChanged || invalidProxy || status.plan.result === 'blocked'
              "
            >
              保存加速设置
            </button>
            <button v-if="proxyChanged" type="button" class="btn" :disabled="busy" @click="resetProxy">
              撤销修改
            </button>
          </div>
        </form>
        <section class="card pad stack">
          <h2 class="row">
            <ScrollText />
            更新日志
            <span class="log-version">{{ status.plan.latest || current }}</span>
          </h2>
          <ul class="notes" v-if="notes.length">
            <li v-for="(line, i) in notes" :key="i">{{ line }}</li>
          </ul>
          <p v-else class="small">此版本暂无更新日志。</p>
        </section>
        <form class="card pad stack" @submit.prevent="confirm('schedule')">
          <div class="spread">
            <h2 class="row">
              <CalendarClock />
              <label for="update-enabled">开启自动更新</label>
            </h2>
            <input
              id="update-enabled"
              type="checkbox"
              role="switch"
              class="switch"
              v-model="plan.enabled"
              :disabled="busy || (!status.online && !plan.enabled && !status.plan.enabled)"
            />
          </div>
          <label class="field">
            每天检查时间（北京时间，UTC+8）
            <input type="time" required v-model="plan.time" :disabled="busy || !plan.enabled" />
          </label>
          <p class="small">
            仅跟踪正式标签，跳过预发布版。请避开备份和业务高峰。新镜像构建完成后会停服备份数据并重建容器，停服时长取决于数据量。
          </p>
          <div>
            <button class="btn primary" :disabled="!changed || busy || (plan.enabled && !status.online)">
              保存计划
            </button>
          </div>
        </form>
      </template>
      <Modal
        v-if="confirming"
        ref="dialog"
        :title="
          confirming === 'proxy'
            ? '确认 GitHub 加速设置'
            : confirming === 'rollback'
              ? '确认版本回滚'
              : confirming === 'upgrade'
                ? '确认升级'
                : '确认更新计划'
        "
        :busy="busy"
        :form-state="[!!code, rollbackMode]"
        @close="closeDialog"
      >
        <form class="stack" @submit.prevent="save">
          <template v-if="confirming === 'proxy' && proxy">
            <p v-if="proxy.enabled" class="proxy-address">
              将使用{{ proxy.mode === 'prefix' ? ' HTTPS 加速前缀' : '正向代理' }}
              <b>{{ proxy.url }}</b>
              。
            </p>
            <p v-else>关闭后将清除代理地址，恢复使用原有 Git 连接。</p>
            <p>保存后请重新检查更新。定时计划保持不变。</p>
          </template>
          <template v-else-if="confirming === 'rollback' && status.previous">
            <p>
              将从
              <b>{{ current }}</b>
              回滚到
              <b>{{ status.previous.before }}</b>
              。
            </p>
            <fieldset class="rollback-options" :disabled="busy" @change="code = error = ''">
              <legend>回滚方式</legend>
              <label :class="{ selected: rollbackMode === 'program' }">
                <input
                  type="radio"
                  name="rollback-mode"
                  v-model="rollbackMode"
                  value="program"
                  aria-label="仅回滚程序"
                />
                <span>
                  <b>仅回滚程序</b>
                  <small>
                    保留当前站点配置和全部业务记录。自动检查数据库兼容性，检查未通过时取消回滚。
                  </small>
                </span>
              </label>
              <label :class="{ selected: rollbackMode === 'snapshot' }">
                <input
                  type="radio"
                  name="rollback-mode"
                  v-model="rollbackMode"
                  value="snapshot"
                  aria-label="回滚程序并恢复备份"
                />
                <span>
                  <b>回滚程序并恢复备份</b>
                  <small>
                    恢复到北京时间 {{ snapshotDate.format(status.previous.snapshot * 1000) }} 的业务数据。
                  </small>
                </span>
              </label>
            </fieldset>
            <p v-if="rollbackMode === 'program'" class="small">
              先比对数据库结构，再停服备份并用旧版程序检查数据副本。提交后将关闭定时更新。
            </p>
            <p v-else class="notice warn">
              将停服备份并关闭定时更新。恢复点之后新增的站点配置和业务记录不会自动合并。保留当前权限与审计，完成后需重新登录。
            </p>
          </template>
          <template v-else-if="confirming === 'upgrade'">
            <p>
              将从
              <b>{{ current }}</b>
              升级到
              <b>{{ status.plan.latest }}</b>
              （提交 {{ status.plan.revision?.slice(0, 8) }}）。
            </p>
            <p class="notice warn">
              镜像构建完成后将停服备份。新版启动或健康检查失败时，系统会尝试恢复旧镜像和升级前的数据。请确认当前可以停服。
            </p>
          </template>
          <p v-else-if="plan.enabled">
            每天北京时间 {{ plan.time }} 检查正式版。有更新时将自动备份、升级并重启服务。
          </p>
          <p v-else>关闭后将停止定时检查。已开始切换容器的升级会继续执行。</p>
          <OTP ref="otp" v-model="code" :disabled="busy" />
          <div v-if="error" class="notice danger">{{ error }}</div>
          <div class="form-actions">
            <button class="btn" type="button" :disabled="busy" @click="dialog?.requestDismiss()">
              取消
            </button>
            <button class="btn primary" :disabled="busy">
              {{
                confirming === 'rollback' ? '确认回滚' : confirming === 'upgrade' ? '确认升级' : '确认保存'
              }}
            </button>
          </div>
        </form>
      </Modal>
    </template>
  </div>
</template>
<style scoped>
.proxy-options {
  border: 0;
  min-width: 0;
  margin: 0;
  padding: 0;
}
.proxy-options legend {
  padding: 0;
  margin-bottom: 10px;
  font-weight: 500;
}
.proxy-address {
  overflow-wrap: anywhere;
}
.rollback-options {
  border: 0;
  padding: 0;
  margin: 0;
  display: grid;
  gap: 10px;
  min-width: 0;
}
.rollback-options legend {
  font-weight: 600;
  margin-bottom: 8px;
  padding: 0;
}
.rollback-options label {
  display: flex;
  gap: 11px;
  align-items: flex-start;
  padding: 13px;
  border: 1px solid var(--line);
  border-radius: 10px;
  cursor: pointer;
}
.rollback-options label.selected {
  background: var(--active);
  border-color: var(--brand);
}
.rollback-options input {
  width: 16px;
  height: 16px;
  margin: 3px 0 0;
  flex: none;
  accent-color: var(--brand);
}
.rollback-options small {
  display: block;
  margin-top: 4px;
  color: var(--dim);
  font-size: 13px;
}
.release-row,
.versions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 18px 42px;
}
.release-row {
  justify-content: space-between;
}
.versions div {
  display: grid;
  gap: 5px;
}
.versions span {
  font-size: 13px;
  color: var(--gray);
}
.versions strong {
  font-size: 24px;
  line-height: 1.25;
  overflow-wrap: anywhere;
}
.available,
.log-version {
  color: var(--brand);
}
.log-version {
  font-size: 13px;
  background: var(--active);
  border-radius: 6px;
  padding: 4px 8px;
  overflow-wrap: anywhere;
}
.notes {
  margin: 0;
  padding-left: 19px;
  display: grid;
  gap: 7px;
  font-size: 14px;
  line-height: 1.75;
  overflow-wrap: anywhere;
  max-height: 320px;
  overflow: auto;
  list-style: disc;
}
.notes li::marker {
  color: var(--brand);
}
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 12px;
}
.stats div,
.setup {
  background: var(--canvas);
  padding: 16px;
  border-radius: 10px;
}
.stats span {
  display: block;
  font-size: 13px;
  color: var(--gray);
  margin-bottom: 8px;
}
.stats b {
  font-size: 18px;
  font-variant-numeric: tabular-nums;
}
.online {
  color: var(--green);
}
.setup {
  font-size: 14px;
  line-height: 1.7;
  gap: 8px;
  overflow-wrap: anywhere;
}
.setup code {
  color: var(--brand);
  white-space: normal;
}
input[type='time'] {
  max-width: 240px;
}
@media (max-width: 600px) {
  .stats {
    grid-template-columns: 1fr;
    gap: 5px;
  }
  .stats div {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 12px;
  }
  .stats div span {
    margin: 0;
  }
  .stats div b {
    font-size: 14px;
  }
}
</style>
