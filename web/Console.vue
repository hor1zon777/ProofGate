<script setup lang="ts">
import AdminSelect from './AdminSelect.vue'
import VersionBadge from './VersionBadge.vue'
import {
  h,
  ref,
  provide,
  computed,
  onMounted,
  onBeforeUnmount,
  defineAsyncComponent,
  watch,
  type Component,
} from 'vue'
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
  Menu,
  House,
  ChevronRight,
  BellRing,
  X,
  RefreshCw,
  CloudDownload,
  LockKeyhole,
} from '@lucide/vue'
import {
  app,
  api,
  confirmDiscard,
  loadSession,
  owner,
  toast,
  notify,
  warn,
  errorText,
  refreshSites,
} from './app'
import Toast from './Toast.vue'
import LoadingStatus from './LoadingStatus.vue'
import Auth from './Auth.vue'
import AccountMenu from './AccountMenu'
import Profile from './Profile.vue'
import Modal from './Modal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import type { PageEditor } from './pageChanges'
import OTP from './OTP.vue'
import PasswordField from './PasswordField.vue'
import Guide from './Guide.vue'
import Sites from './Sites.vue'
import PolicyView from './Policy.vue'
import Logs from './Logs.vue'
import UsersView from './Users.vue'
import Backups from './Backups.vue'
const dialog = ref<InstanceType<typeof Modal>>()
const discardDialog = ref<InstanceType<typeof ConfirmDialog>>()
provide(confirmDiscard, async () => {
  if (!discardDialog.value) return false
  return discardDialog.value.ask({
    title: '放弃修改？',
    message: '表单中有尚未保存的修改。放弃后，这些修改将丢失。',
    cancel: '继续编辑',
    action: '放弃修改',
    destructive: true,
  })
})

const otp = ref<InstanceType<typeof OTP>>()
function asyncPage(loader: () => Promise<{ default: Component }>) {
  return defineAsyncComponent({
    loader,
    loadingComponent: () => h('div', { 'aria-busy': true }, [h(LoadingStatus)]),
    delay: 0,
  })
}
const Protection = asyncPage(() => import('./Protection.vue'))
const Updates = asyncPage(() => import('./Updates.vue'))
const editor = ref<PageEditor>()
const Security = asyncPage(() => import('./Security.vue'))
const Monitor = asyncPage(() => import('./Monitor.vue'))
const Analysis = asyncPage(() => import('./Analysis.vue'))
const Alerts = asyncPage(() => import('./Alerts.vue'))
const Overview = asyncPage(() => import('./Overview.vue'))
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
  showProfile = ref(false),
  showPassword = ref(false),
  pending = ref(false)
const password = ref({ old: '', password: '', code: '' }),
  passwordError = ref('')
const viewport = ref<HTMLElement>()
const drawerButton = ref<HTMLButtonElement>()
const closeDrawer = ref<HTMLButtonElement>()
const narrow = matchMedia('(max-width: 950px)')
function dismissDrawer() {
  drawer.value = false
}
watch(
  drawer,
  (open) => {
    if (open) closeDrawer.value?.focus()
    else if (narrow.matches) drawerButton.value?.focus()
  },
  { flush: 'post' },
)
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
    { id: 'updates', title: '自动更新', icon: CloudDownload, show: owner.value },
    { id: 'audit', title: '操作审计', icon: ScrollText, show: owner.value },
  ].filter((n) => n.show)
})
const current = computed(() => menus.value.find((n) => n.id === route.value) || menus.value[0])
async function go() {
  const target = location.hash
  if (editor.value && target !== '#' + current.value.id) {
    const accepted = await editor.value.leave()
    if (target !== location.hash) return
    if (!accepted) {
      history.replaceState(null, '', '#' + current.value.id)
      return
    }
  }
  const next = new URLSearchParams(location.hash.slice(1)).get('invite')
  if (next) {
    history.replaceState(null, '', location.pathname)
    invitation.value = next
  }
  route.value = location.hash.slice(1)
  drawer.value = false
  toast.value = null
  viewport.value?.scrollTo(0, 0)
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
  narrow.addEventListener('change', dismissDrawer)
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
  narrow.removeEventListener('change', dismissDrawer)
  clearInterval(poll)
})
async function reload() {
  if (editor.value && !(await editor.value.leave())) return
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
  if (editor.value && !(await editor.value.leave())) return
  try {
    const result = await api<{ trustedName?: string }>('logout', {})
    app.trustedName = result.trustedName || ''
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
    await dialog.value?.close()
    notify('密码已修改，请重新登录')
    app.trustedName = ''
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
  <div v-if="loading || failure" class="boot" :aria-busy="loading">
    <div v-if="failure" class="stack">
      <div class="notice danger">
        <BellRing />
        {{ failure }}
      </div>
      <button class="btn" @click="init">重试</button>
    </div>
    <LoadingStatus v-else>正在加载控制台</LoadingStatus>
  </div>
  <Auth v-else-if="!app.user || invitation" :key="invitation" :token="invitation" @done="loggedIn" />
  <div v-else ref="viewport" class="console" @keydown.esc="dismissDrawer">
    <Transition name="shade">
      <button
        v-if="drawer"
        class="shade"
        tabindex="-1"
        aria-label="关闭侧栏"
        @click="dismissDrawer"
      ></button>
    </Transition>
    <aside id="console-nav" :class="{ open: drawer }" aria-label="控制台导航">
      <div class="side-brand spread">
        <a class="brand" :href="'#' + menus[0].id" @click="dismissDrawer">
          <img src="/mark.svg" alt="" />
          ProofGate
        </a>
        <button ref="closeDrawer" class="mobile icon-btn flat" @click="dismissDrawer" aria-label="关闭">
          <X />
        </button>
      </div>
      <nav>
        <div v-for="m in menus" :key="m.id">
          <h3 v-if="m.group">{{ m.group }}</h3>
          <a
            :href="'#' + m.id"
            :aria-current="current.id === m.id ? 'page' : undefined"
            :class="{ selected: current.id === m.id }"
            @click="dismissDrawer"
          >
            <component :is="m.icon" />
            {{ m.title }}
            <span v-if="m.id === 'alerts' && app.alertCount" class="count-badge">
              {{ app.alertCount }}
            </span>
          </a>
        </div>
      </nav>
      <div v-if="app.demo" class="side-bottom">
        <a :href="app.origin" class="row">
          <ExternalLink />
          在线演示
        </a>
      </div>
      <VersionBadge class="sidebar-version" />
    </aside>
    <div class="shell" :inert="drawer">
      <header class="topbar spread">
        <div class="crumb row">
          <button
            ref="drawerButton"
            class="icon-btn flat mobile"
            aria-label="展开侧栏"
            aria-controls="console-nav"
            :aria-expanded="drawer"
            @click="drawer = true"
          >
            <Menu />
          </button>
          <a class="console-root row" :href="'#' + menus[0].id">
            <House />
            控制台
          </a>
          <ChevronRight />
          <b aria-current="page">{{ current.title }}</b>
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
            <span v-if="app.alertCount" class="count-badge">{{ app.alertCount }}</span>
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
            <LoadingStatus v-if="reloading" aria-label="正在刷新数据" />
            <RefreshCw v-else />
          </button>
          <AccountMenu
            :name="app.user.displayName || app.user.name"
            :email="app.user.email"
            @profile="showProfile = true"
            @password="changePwd"
            @logout="logout"
          />
        </div>
      </header>
      <main class="main" :aria-busy="reloading" :inert="reloading" :key="current.id + ':' + app.refresh">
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
        <Protection ref="editor" v-else-if="current.id === 'protection'" />
        <Updates ref="editor" v-else-if="current.id === 'updates'" />
        <Security ref="editor" v-else-if="current.id === 'security'" />
        <UsersView v-else-if="current.id === 'users'" />
        <Backups v-else-if="current.id === 'backups'" />
        <template v-else-if="current.id === 'guide'">
          <div class="page-head">
            <div>
              <h1>接入指南</h1>
              <p>在业务网页中引入 ProofGate</p>
            </div>
            <AdminSelect v-model="app.selected" aria-label="选择站点">
              <option value="">通用示例</option>
              <option v-for="s in app.sites.filter((v) => v.id !== 'local_demo')" :value="s.id" :key="s.id">
                {{ s.name }}
              </option>
            </AdminSelect>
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
    <ConfirmDialog ref="discardDialog" />
    <Profile v-if="showProfile" :user="app.user" @close="showProfile = false" />
    <Modal
      ref="dialog"
      v-if="showPassword"
      title="修改密码"
      :busy="pending"
      :form-state="[!!password.old, !!password.password, !!password.code]"
      @close="showPassword = false"
    >
      <form class="stack" @submit.prevent="savePassword">
        <PasswordField
          label="当前密码"
          v-model="password.old"
          autocomplete="current-password"
          :disabled="pending"
        />
        <PasswordField
          label="新密码"
          v-model="password.password"
          autocomplete="new-password"
          placeholder="至少 12 个字符"
          minlength="12"
          :disabled="pending"
        />
        <OTP ref="otp" :disabled="pending" v-model="password.code" />
        <p class="small">密码修改后，所有设备将退出登录并取消信任。</p>
        <div v-if="passwordError" class="notice danger">{{ passwordError }}</div>
        <div class="form-actions">
          <button class="btn" type="button" :disabled="pending" @click="dialog?.requestDismiss()">
            取消
          </button>
          <button class="btn primary" :disabled="pending">确认修改</button>
        </div>
      </form>
    </Modal>
  </div>
  <Toast />
</template>
