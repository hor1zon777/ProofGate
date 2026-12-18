<script setup lang="ts">
import VersionBadge from './VersionBadge.vue'
import { ref, computed, onMounted, onBeforeUnmount, defineAsyncComponent } from 'vue'
import {
  Activity,
  Gauge,
  ChartColumnBig,
  LayoutDashboard,
  Globe2,
  ShieldCheck,
  ScrollText,
  Users,
  HardDrive,
  KeyRound,
  BookOpen,
  ExternalLink,
  PanelLeft,
  ChevronRight,
  BellRing,
  X,
  CircleCheck,
  CircleAlert,
  LoaderCircle,
  LogOut,
  RefreshCw,
  LockKeyhole,
} from '@lucide/vue'
import { app, api, loadSession, roleName, owner, toast, warn, errorText, refreshSites } from './app'
import Auth from './Auth.vue'
import Modal from './Modal.vue'
import OTP from './OTP.vue'
import Guide from './Guide.vue'
import Sites from './Sites.vue'
import PolicyView from './Policy.vue'
import Logs from './Logs.vue'
import UsersView from './Users.vue'
import Backups from './Backups.vue'

const otp = ref<InstanceType<typeof OTP>>()
const Protection = defineAsyncComponent(() => import('./Protection.vue'))
const editor = ref<InstanceType<typeof PolicyView>>()
const Security = defineAsyncComponent(() => import('./Security.vue'))
const Monitor = defineAsyncComponent(() => import('./Monitor.vue'))
const Analysis = defineAsyncComponent(() => import('./Analysis.vue'))
const Alerts = defineAsyncComponent(() => import('./Alerts.vue'))
const Overview = defineAsyncComponent(() => import('./Overview.vue'))
const route = ref(location.hash.slice(1))
const invitation = ref(new URLSearchParams(location.hash.slice(1)).get('invite') || '')
if (invitation.value) {
  history.replaceState(null, '', location.pathname)
  route.value = ''
}
const loading = ref(true),
  reloading = ref(false),
  failure = ref(''),
  drawer = ref(false),
  showPassword = ref(false),
  pending = ref(false)
const password = ref({ old: '', password: '', code: '' }),
  passwordError = ref('')
const menus = computed(() => {
  const backup = app.user?.role === 'backup'
  return [
    { id: 'dashboard', title: '数据总览', icon: LayoutDashboard, show: !backup, group: '工作区' },
    { id: 'monitor', title: '实时监控', icon: Gauge, show: !backup },
    { id: 'analysis', title: '分析报告', icon: ChartColumnBig, show: !backup },
    { id: 'sites', title: '站点管理', icon: Globe2, show: !backup },
    { id: 'policy', title: '风控策略', icon: ShieldCheck, show: !backup },
    { id: 'events', title: '验证日志', icon: Activity, show: !backup },
    { id: 'guide', title: '接入指南', icon: BookOpen, show: !backup },
    { id: 'backups', title: '备份与恢复', icon: HardDrive, show: owner.value || backup, group: '系统管理' },
    { id: 'alerts', title: '告警中心', icon: BellRing, show: owner.value },
    { id: 'users', title: '成员与权限', icon: Users, show: owner.value },
    { id: 'security', title: '安全中心', icon: LockKeyhole, show: true },
    { id: 'protection', title: '密钥与数据保护', icon: KeyRound, show: owner.value },
    { id: 'audit', title: '操作审计', icon: ScrollText, show: owner.value },
  ].filter((n) => n.show)
})
const current = computed(() => menus.value.find((n) => n.id === route.value) || menus.value[0])
function go() {
  if (current.value?.id === 'policy' && location.hash !== '#policy' && editor.value?.leave() === false) {
    history.replaceState(null, '', '#policy')
    return
  }
  const next = new URLSearchParams(location.hash.slice(1)).get('invite')
  if (next) {
    history.replaceState(null, '', location.pathname)
    invitation.value = next
  }
  route.value = location.hash.slice(1)
  drawer.value = false
  toast.value = null
  window.scrollTo(0, 0)
}
async function loggedIn() {
  invitation.value = ''
  route.value = 'dashboard'
  await init()
  location.hash = app.user?.role === 'backup' ? 'backups' : 'dashboard'
}
async function init() {
  loading.value = true
  failure.value = ''
  try {
    await loadSession()
  } catch (e) {
    failure.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(() => {
  void init()
  window.addEventListener('hashchange', go)
})
const poll = window.setInterval(async () => {
  if (owner.value && !document.hidden && !['backups', 'alerts'].includes(route.value)) {
    try {
      app.alertCount = (await api<{ count: number }>('alerts?count=1')).count
    } catch {
      /* next refresh retries */
    }
  }
}, 15000)
onBeforeUnmount(() => {
  window.removeEventListener('hashchange', go)
  clearInterval(poll)
})
async function reload() {
  if (editor.value?.leave() === false) return
  reloading.value = true
  try {
    await refreshSites()
    app.refresh++
  } catch (e) {
    warn(e)
  } finally {
    reloading.value = false
  }
}
async function logout() {
  try {
    await api('logout', {})
    app.user = null
    app.sites = []
    location.hash = ''
    drawer.value = false
  } catch (e) {
    warn(e)
  }
}
function changePwd() {
  password.value = { old: '', password: '', code: '' }
  passwordError.value = ''
  showPassword.value = true
}
async function savePassword() {
  if (pending.value) return
  pending.value = true
  try {
    await api('password', password.value)
    await otp.value?.showSuccess()
    showPassword.value = false
    app.user = null
    app.sites = []
  } catch (e) {
    otp.value?.showError(e)
    passwordError.value = errorText(e)
  } finally {
    pending.value = false
  }
}
</script>
<template>
  <div v-if="loading || failure" class="boot">
    <div v-if="failure" class="stack">
      <div class="notice danger">
        <BellRing />
        {{ failure }}
      </div>
      <button class="btn" @click="init">重试</button>
    </div>
    <LoaderCircle v-else class="spin" />
  </div>
  <Auth v-else-if="!app.user || invitation" :key="invitation" :token="invitation" @done="loggedIn" />
  <div v-else class="console">
    <Transition name="shade">
      <button v-if="drawer" class="shade" aria-label="关闭侧栏" @click="drawer = false"></button>
    </Transition>
    <aside :class="{ open: drawer }">
      <div class="side-brand spread">
        <a class="brand" href="#dashboard">
          <img src="/mark.svg" alt="" />
          ProofGate
        </a>
        <button class="mobile icon-btn flat" @click="drawer = false" aria-label="关闭"><X /></button>
      </div>
      <nav>
        <div v-for="m in menus" :key="m.id">
          <h3 v-if="m.group">{{ m.group }}</h3>
          <a
            :href="'#' + m.id"
            :aria-current="current.id === m.id ? 'page' : undefined"
            :class="{ selected: current.id === m.id }"
            @click="drawer = false"
          >
            <component :is="m.icon" />
            {{ m.title }}
            <span v-if="m.id === 'alerts' && app.alertCount" class="pill danger" style="margin-left: auto">
              {{ app.alertCount }}
            </span>
          </a>
        </div>
      </nav>
      <div class="side-bottom">
        <a v-if="app.demo" :href="app.origin" class="row">
          <ExternalLink />
          在线演示
        </a>
        <button class="row" @click="changePwd">
          <KeyRound />
          修改密码
        </button>
        <div class="profile row">
          <span class="avatar">{{ app.user.name.slice(0, 1).toUpperCase() }}</span>
          <div>
            <b>{{ app.user.name }}</b>
            <small>{{ roleName[app.user.role] }}</small>
          </div>
          <button class="icon-btn flat" title="退出登录" aria-label="退出登录" @click="logout">
            <LogOut />
          </button>
        </div>
      </div>
    </aside>
    <div class="shell">
      <header class="topbar spread">
        <div class="crumb row">
          <button
            class="icon-btn flat mobile"
            aria-label="展开侧栏"
            :aria-expanded="drawer"
            @click="drawer = true"
          >
            <PanelLeft />
          </button>
          <span class="console-root">控制台</span>
          <ChevronRight />
          <b>{{ current.title }}</b>
          <VersionBadge />
        </div>
        <div class="row">
          <a
            v-if="owner"
            href="#alerts"
            class="icon-btn flat"
            :class="{ alarm: app.alertCount }"
            aria-label="查看告警"
            :title="app.alertCount + ' 条未确认告警'"
          >
            <BellRing />
          </a>
          <span class="secure-session">
            <LockKeyhole />
            已通过双重认证
          </span>
          <button
            class="icon-btn"
            title="刷新数据"
            aria-label="刷新数据"
            @click="reload"
            :disabled="reloading"
          >
            <RefreshCw :class="{ spin: reloading }" />
          </button>
        </div>
      </header>
      <main class="main" :key="current.id + ':' + app.refresh">
        <Overview v-if="current.id === 'dashboard'" />
        <Monitor v-else-if="current.id === 'monitor'" />
        <Analysis v-else-if="current.id === 'analysis'" />
        <Alerts v-else-if="current.id === 'alerts'" />
        <Sites v-else-if="current.id === 'sites'" />
        <PolicyView ref="editor" v-else-if="current.id === 'policy'" />
        <Logs
          v-else-if="current.id === 'events' || current.id === 'audit'"
          :key="current.id"
          :audit="current.id === 'audit'"
        />
        <Protection v-else-if="current.id === 'protection'" />
        <Security v-else-if="current.id === 'security'" />
        <UsersView v-else-if="current.id === 'users'" />
        <Backups v-else-if="current.id === 'backups'" />
        <template v-else-if="current.id === 'guide'">
          <div class="page-head">
            <div>
              <h1>接入指南</h1>
              <p>在业务网页中引入 ProofGate</p>
            </div>
            <select v-model="app.selected" aria-label="选择站点">
              <option value="">通用示例</option>
              <option v-for="s in app.sites.filter((v) => v.id !== 'local_demo')" :value="s.id" :key="s.id">
                {{ s.name }}
              </option>
            </select>
          </div>
          <div class="card pad">
            <Guide
              :origin="app.origin"
              :site="app.sites.find((s) => s.id === app.selected && s.id !== 'local_demo')"
            />
          </div>
        </template>
      </main>
    </div>
    <Modal v-if="showPassword" title="修改密码" :busy="pending" @close="showPassword = false">
      <form class="stack" @submit.prevent="savePassword">
        <label class="field">
          当前密码
          <input v-model="password.old" type="password" autocomplete="current-password" required />
        </label>
        <label class="field">
          新密码
          <input
            v-model="password.password"
            type="password"
            autocomplete="new-password"
            placeholder="至少 12 个字符"
            minlength="12"
            required
          />
        </label>
        <OTP ref="otp" :disabled="pending" v-model="password.code" />
        <p class="small">密码修改后，所有设备需要重新登录。</p>
        <div v-if="passwordError" class="notice danger">{{ passwordError }}</div>
        <div class="form-actions">
          <button class="btn" type="button" :disabled="pending" @click="showPassword = false">取消</button>
          <button class="btn primary" :disabled="pending">确认修改</button>
        </div>
      </form>
    </Modal>
  </div>
  <Transition name="toast">
    <div v-if="toast" :class="['toast', toast.type]" role="status">
      <CircleCheck v-if="toast.type === 'good'" />
      <CircleAlert v-else />
      {{ toast.text }}
    </div>
  </Transition>
</template>
