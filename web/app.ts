import { computed, reactive, ref, type InjectionKey } from 'vue'
export const confirmDiscard: InjectionKey<() => Promise<boolean>> = Symbol('confirmDiscard')
export type Role = 'owner' | 'operator' | 'reader' | 'key' | 'backup'
export interface User {
  id: string
  trusted?: boolean
  name: string
  displayName?: string
  email?: string
  role: Role
  site: string
  grants: string
}
export type Condition = { signal: string; op: 'gte' | 'lt' | 'eq' | 'unknown'; value: number }
export interface Group {
  match: 'any' | 'all'
  conditions: Condition[]
  groups?: Group[]
}
export interface CustomRule extends Group {
  starts?: number
  expires?: number
  from?: string
  until?: string
  name: string
  enabled: boolean
  observe: boolean
  effect: 'boost' | 'step_up' | 'deny'
}
export interface Policy {
  cost?: number
  guard?: { minimum: number; completionDrop: number; timeoutRise: number }
  algorithm?: 'pbkdf2' | 'argon2id' | 'scrypt'
  algorithmVersion?: number
  desktopBudget?: number
  memoryKiB?: number
  lowPower?: boolean
  mobileBudget?: number
  mobileDuty?: number
  overrides?: Record<string, Policy>
  rules?: CustomRule[]
  work: number
  perIp: number
  perSession: number
  perSubject: number
  perMinute: number
  perDay: number
  boost: number
  stepUp: number
  rollout: number
  ttl: number
  cooldown: number
}
export interface Site {
  id: string
  name: string
  origins: string[]
  actions: string[]
  active: boolean
  keyRev: number
  version: number
  policy: Policy
  created: number
  updated: number
}
export interface Entry {
  id: number
  at: number
  site: string
  action: string
  flow: string
  stage: string
  reason: string
  version: number
  risk: string
  ms: number
  device: string
}
export const roleName: Record<Role, string> = {
  owner: '平台管理员',
  operator: '策略编辑',
  reader: '站点只读',
  key: '密钥管理',
  backup: '备份管理员',
}
export const stages: Record<string, string> = {
  issued: '挑战签发',
  solved: '计算通过',
  verified: '复验通过',
  business_completed: '独立业务完成',
  business_failed: '独立业务失败',
  business_abandoned: '明确放弃',
  business_unknown: '业务结果未知',
  completed: '业务完成',
  denied: '请求拒绝',
  abuse: '确认滥用',
  legitimate: '复核正常',
}
export const reasons: Record<string, string> = {
  baseline: '常规策略',
  extreme: '极高风险',
  banned: '封禁名单',
  day: '每日配额',
  minute: '站点频率',
  ip: 'IP 频率',
  subject: '对象频率',
  session: '会话频率',
  cooldown: '冷却期',
  step_up: '追加验证',
  boost: '提高难度',
  observe: '观察命中',
  invalid_ticket: '票据无效或已使用',
  spent_proof: '挑战不可用',
  demo: '本地体验',
  alternative: '独立业务核验',
  feedback: '业务反馈',
}
export const roleGrants: Record<string, string> = {
  list: '查看与校验',
  create: '创建备份',
  export: '下载',
  import: '导入',
  delete: '删除',
  restore: '试恢复与恢复',
  plan: '管理计划与保留',
  approve: '双人审批（含成员授权与安全设置）',
}
export const app = reactive<{
  trustedName: string
  alertCount: number
  user: User | null
  sites: Site[]
  templates: Record<string, Policy>
  origin: string
  demo: boolean
  setup: boolean
  sdk?: { version: string; path: string; integrity?: string }
  adminOrigin: string
  proxy: string
  ipHeader: string
  protected: boolean
  recovery: boolean
  selected: string
  refresh: number
}>({
  trustedName: '',
  alertCount: 0,
  user: null,
  sites: [],
  templates: {},
  origin: location.origin,
  demo: false,
  setup: false,
  adminOrigin: '',
  proxy: '',
  ipHeader: '',
  protected: false,
  recovery: false,
  selected: '',
  refresh: 0,
})
export const owner = computed(() => app.user?.role === 'owner')
export const site = computed(() => app.sites.find((s) => s.id === app.selected) || app.sites[0])
export const canEdit = computed(() => owner.value || app.user?.role === 'operator')
export const canKey = computed(() => owner.value || app.user?.role === 'key')
export function canBackup(perm: string) {
  return owner.value || !!app.user?.grants.split(',').includes(perm)
}
export const siteLabel = (id: string) => app.sites.find((s) => s.id === id)?.name || id || '平台'
export const time = (n: number, withoutYear = false) => {
  if (!n) return '—'
  const d = new Date(n * 1000),
    z = (i: number) => String(i).padStart(2, '0')
  return (
    (withoutYear ? '' : d.getFullYear() + '-') +
    z(d.getMonth() + 1) +
    '-' +
    z(d.getDate()) +
    ' ' +
    z(d.getHours()) +
    ':' +
    z(d.getMinutes()) +
    ':' +
    z(d.getSeconds())
  )
}
export function size(n: number) {
  if (!Number.isFinite(n)) return '—'
  const i = Math.min(3, Math.floor(Math.log(Math.max(1, n)) / Math.log(1024)))
  return (n / 1024 ** i).toFixed(i ? 1 : 0) + ' ' + ['B', 'KiB', 'MiB', 'GiB'][i]
}
export async function api<T = unknown>(path: string, data?: unknown): Promise<T> {
  const r = await response(path, data)
  return r.json()
}
export class APIError extends Error {
  constructor(
    public code: string,
    message: string,
  ) {
    super(message)
  }
}
export async function response(path: string, data?: unknown) {
  const file = data instanceof File
  const r = await fetch('/api/' + path, {
    method: data === undefined ? 'GET' : 'POST',
    headers: {
      'X-Pow-Request': '1',
      'Content-Type': file ? 'application/octet-stream' : 'application/json',
    },
    body: file ? data : data === undefined ? undefined : JSON.stringify(data),
    cache: 'no-store',
  })
  if (!r.ok) {
    const b = await r.json().catch(() => ({}))
    if (r.status === 401 && b.code === 'unauthorized') {
      app.user = null
      app.sites = []
      app.selected = ''
    }
    if (b.code === 'invalid_code' && app.user?.trusted) {
      app.user.trusted = false
      app.trustedName = ''
    }
    throw new APIError(b.code || 'unknown', b.message || '请求未成功，请重试')
  }
  return r
}
export function errorText(e: unknown) {
  return e instanceof APIError ? e.message : '网络或服务异常，请稍后重试'
}
export const toast = ref<{ text: string; type: string } | null>(null)
export function notify(text: string, type = 'good') {
  toast.value = { text, type }
}
export function warn(e: unknown) {
  notify(errorText(e), 'danger')
}
export async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    notify('已复制到剪贴板')
  } catch {
    notify('无法访问剪贴板，请手动复制', 'danger')
  }
}
export async function refreshSites() {
  if (!app.user || app.user.role === 'backup') {
    app.sites = []
    return
  }
  const result = await api<{ sites: Site[]; templates: Record<string, Policy> }>('sites')
  app.sites = result.sites
  app.templates = result.templates
  if (app.selected && !app.sites.some((s) => s.id === app.selected)) app.selected = ''
}
export async function loadSession() {
  const data = await api<{
    user: User | null
    trustedName?: string
    origin: string
    setup?: boolean
    adminOrigin?: string
    proxy?: string
    ipHeader?: string
    protected?: boolean
    recovery?: boolean
    demo: boolean
    maintenance?: boolean
    sdk?: { version: string; path: string; integrity?: string }
  }>('session')
  if (data.maintenance) throw new APIError('maintenance', '正在进行数据库维护，请稍后重试')
  app.sdk = data.sdk
  app.origin = data.origin
  app.setup = !!data.setup
  app.adminOrigin = data.adminOrigin || ''
  app.proxy = data.proxy || ''
  app.ipHeader = data.ipHeader || ''
  app.protected = !!data.protected
  app.recovery = !!data.recovery
  app.demo = data.demo
  if (data.user?.role !== 'backup' && data.user) {
    const result = await api<{ sites: Site[]; templates: Record<string, Policy> }>('sites')
    app.sites = result.sites
    app.templates = result.templates
  } else app.sites = []
  app.alertCount = 0
  app.user = data.user
  app.trustedName = data.user?.trusted ? data.user.name : data.trustedName || ''
  if (data.user?.role === 'owner') {
    try {
      app.alertCount = (await api<{ count: number }>('alerts?count=1')).count
    } catch {
      /* transient errors retry on refresh */
    }
  }
  app.selected = data.user?.site || ''
}
