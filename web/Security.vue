<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import FormField from './FormField.vue'
import { ref, onMounted } from 'vue'
import { ShieldCheck, Fingerprint, Monitor, History, TriangleAlert, KeyRound } from '@lucide/vue'
import { api, app, notify, time, errorText } from './app'
import { passkey } from './passkey'
import { usePageForm } from './pageChanges'
import Modal from './Modal.vue'
import OTP from './OTP.vue'
import CDNSettings from './CDNSettings.vue'
import type { CDNConfig, CDNStatus } from './cdn'
const dialog = ref<InstanceType<typeof Modal>>()

type Login = {
  id: number
  at: number
  name: string
  device: string
  ip: string
  method: string
  alert: string
  handler: string
  result: string
}
type Security = {
  cdn?: CDNStatus
  settings?: { idle: number; hours: number; members: boolean; restore: boolean; networks: string }
  sessions: { id: string; started: number; seen: number; device: string; ip: string; current: number }[]
  devices: { id: string; created: number; expires: number; device: string; ip: string; current: number }[]
  keys: { id: string; created: number; label: string }[]
  remaining: number
  alerts: Login[]
  history: Login[]
  requests: {
    id: string
    name: string
    action: string
    target: string
    state: string
    reviewer: string
    expires: number
    eligible: number
  }[]
}
const otp = ref<InstanceType<typeof OTP>>()
const methods: Record<string, string> = {
  totp: '动态口令',
  trusted: '密码与可信设备',
  activation: '激活账户',
  passkey: '通行密钥',
  failed: '登录失败',
  recovery: '恢复码',
}
const actions: Record<string, string> = {
  cdn: '修改 CDN 与真实 IP 设置',
  settings: '修改安全设置',
  invite: '授予成员权限',
  restore: '恢复备份',
  'update.rollback': '回滚 Docker 版本',
  toggle: '修改账户状态',
}
const statuses: Record<string, string> = {
  pending: '等待审批',
  approved: '已批准，等待执行',
  rejected: '已拒绝',
  used: '已执行授权',
}
const titles: Record<string, string> = {
  cdn: '保存 CDN 设置',
  settings: '保存安全设置',
  bind: '绑定通行密钥',
  remove: '移除通行密钥',
  codes: '生成恢复码',
  resolve: '处理异常登录',
  approve: '审批申请',
  revoke: '撤销会话',
  forget: '取消设备信任',
  show: '请保存恢复码',
}
const data = ref<Security>(),
  error = ref(''),
  busy = ref(false),
  mode = ref(''),
  id = ref(''),
  code = ref(''),
  label = ref(''),
  confirm = ref(''),
  result = ref(''),
  codes = ref<string[]>([])
const loading = ref(true)
const settingsForm = usePageForm<NonNullable<Security['settings']>>()
const { values: settings } = settingsForm
const cdnForm = usePageForm<CDNConfig>()
const { values: cdn, changed: cdnChanged } = cdnForm
defineExpose({ leave: () => (cdnChanged.value ? cdnForm.leave() : settingsForm.leave()) })
async function load() {
  loading.value = true
  try {
    data.value = await api<Security>('security')
    settingsForm.load(data.value.settings)
    cdnForm.load(data.value.cdn && { ...data.value.cdn.config })
  } catch (e) {
    error.value = errorText(e)
  } finally {
    loading.value = false
  }
}
function open(action = '', target = '', text = '') {
  mode.value = action
  id.value = target
  label.value = text
  code.value = confirm.value = error.value = result.value = ''
  codes.value = []
}
async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (mode.value === 'cdn' && data.value && cdn.value) {
      const status = await api<CDNStatus>('security/cdn', { config: cdn.value, code: code.value })
      data.value.cdn = status
      cdnForm.markSaved()
      cdnForm.load({ ...status.config })
      await otp.value?.showSuccess()
    } else if (mode.value === 'bind') {
      await passkey(label.value, code.value)
      await otp.value?.showSuccess()
    } else {
      const response = await api<{ codes?: string[] }>('security/' + mode.value, {
        id: id.value,
        code: code.value,
        result: result.value,
        confirm: confirm.value,
        settings: mode.value === 'settings' ? settings.value : undefined,
      })
      if (mode.value === 'settings') settingsForm.markSaved()
      if (mode.value === 'forget' && data.value?.devices.some((d) => d.id === id.value && d.current)) {
        if (app.user) app.user.trusted = false
        app.trustedName = ''
      }
      await otp.value?.showSuccess()
      if (response.codes) {
        codes.value = response.codes
        mode.value = 'show'
        await load()
        return
      }
      if (
        mode.value === 'revoke' &&
        (id.value === 'all' || data.value?.sessions.some((s) => s.id === id.value && s.current))
      ) {
        await dialog.value?.close()
        location.reload()
        return
      }
    }
    const savedCDN = mode.value === 'cdn'
    await dialog.value?.close()
    notify(savedCDN ? 'CDN 与真实 IP 设置已生效' : '安全中心已更新')
    await load()
  } catch (e) {
    otp.value?.showError(e)
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>
<template>
  <div class="page-head">
    <div>
      <h1>安全中心</h1>
      <p>管理登录方式、活跃会话与敏感操作</p>
    </div>
  </div>
  <div v-if="error && !mode" class="notice danger">{{ error }}</div>
  <div v-if="loading && !data" aria-busy="true">
    <LoadingStatus class="empty">正在读取安全设置</LoadingStatus>
  </div>
  <div v-if="data" class="stack security" :aria-busy="loading">
    <section class="card pad stack">
      <div class="spread wrap">
        <h2 class="row">
          <Fingerprint />
          通行密钥
        </h2>
        <button class="btn primary" @click="open('bind')">绑定通行密钥</button>
      </div>
      <p>
        可添加支持用户验证的 Windows Hello、Touch ID、Face ID 或 FIDO2 安全密钥。密码与动态口令仍可登录。
      </p>
      <div v-for="k in data.keys" :key="k.id" class="spread wrap">
        <div>
          <b>{{ k.label }}</b>
          · {{ time(k.created) }}
          <p class="small">{{ k.id }}</p>
        </div>
        <button class="btn" @click="open('remove', k.id, k.label)">移除</button>
      </div>
      <div class="spread wrap">
        <div>
          <h2 class="row">
            <KeyRound />
            一次性恢复码
          </h2>
          <p>剩余 {{ data.remaining }} 个。遗失验证器时可代替动态口令。</p>
        </div>
        <button class="btn" @click="open('codes')">生成恢复码</button>
      </div>
    </section>
    <section class="card pad stack">
      <h2 class="row">
        <ShieldCheck />
        可信设备
      </h2>
      <p>信任有效期为 30 天。普通退出会保留信任，退出所有设备会同时取消全部信任。</p>
      <p v-if="!data.devices.length">暂无可信设备。</p>
      <div v-for="device in data.devices" :key="device.id" class="spread wrap">
        <div class="device">
          <b v-if="device.current" class="pill good">本浏览器</b>
          {{ device.device }}
          <p>{{ device.ip }} · {{ time(device.created) }} 添加</p>
          <small>{{ time(device.expires) }} 到期</small>
        </div>
        <button class="btn" @click="open('forget', device.id, device.ip + ' · ' + time(device.created))">
          取消信任
        </button>
      </div>
    </section>
    <section class="card">
      <div class="card-head wrap">
        <h2 class="row">
          <Monitor />
          活跃会话
        </h2>
        <button class="btn" @click="open('revoke', 'all', '所有设备（包括当前设备）')">退出所有设备</button>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>登录设备</th>
              <th>地址</th>
              <th>登录时间</th>
              <th>最近活动</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in data.sessions" :key="s.id">
              <td class="device">
                <b v-if="s.current" class="pill good">当前设备</b>
                {{ s.device }}
              </td>
              <td>{{ s.ip }}</td>
              <td data-label="登录时间">{{ time(s.started) }}</td>
              <td data-label="最近活动">{{ time(s.seen) }}</td>
              <td>
                <button class="link" @click="open('revoke', s.id, s.ip + ' · ' + time(s.started))">
                  撤销
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <section class="card pad stack">
      <h2 class="row">
        <TriangleAlert />
        异常登录提醒
      </h2>
      <p v-if="!data.alerts.length">暂未发现异常登录。</p>
      <div class="spread wrap" v-for="a in data.alerts" :key="a.id">
        <div>
          <b>{{ a.name }} · {{ a.alert }}</b>
          <p>{{ time(a.at) }} · {{ a.ip }}</p>
          <small>{{ a.device }}</small>
        </div>
        <span v-if="a.handler">{{ a.handler }} · {{ a.result }}</span>
        <button v-else class="btn" @click="open('resolve', String(a.id), a.name + ' · ' + a.alert)">
          处理
        </button>
      </div>
    </section>
    <section class="card pad stack">
      <h2 class="row">
        <ShieldCheck />
        双人审批
      </h2>
      <p>申请有效期 10 分钟。获批后请申请人重新提交相同操作。</p>
      <p v-if="!data.requests.length">暂无有效申请。</p>
      <div v-for="v in data.requests" :key="v.id" class="spread wrap">
        <div>
          <b>{{ v.name }} · {{ actions[v.action] }}</b>
          <p>{{ v.target }}</p>
          <small>{{ v.id }} · 截止 {{ time(v.expires) }} · {{ statuses[v.state] }} {{ v.reviewer }}</small>
        </div>
        <button
          class="btn"
          v-if="v.eligible && v.state === 'pending'"
          @click="open('approve', v.id, actions[v.action] + ' · ' + v.target)"
        >
          审批
        </button>
      </div>
    </section>
    <CDNSettings
      v-if="data.cdn && cdn"
      v-model="cdn"
      :status="data.cdn"
      :changed="cdnChanged"
      :busy="busy || loading"
      @save="open('cdn', '', '保存后立即生效，本次请求将识别为 ' + $event)"
    />
    <section class="card pad stack" v-if="settings">
      <h2>管理端访问与审批设置</h2>
      <div class="form-grid">
        <label class="field">
          空闲超时（分钟）
          <input type="number" min="1" max="1440" v-model.number="settings.idle" />
        </label>
        <label class="field">
          会话上限（小时）
          <input type="number" min="1" max="168" v-model.number="settings.hours" />
        </label>
      </div>
      <label class="field">
        允许访问管理端的网段
        <textarea
          rows="2"
          placeholder="每行一个 CIDR，例如 192.0.2.0/24，留空不限制"
          v-model.trim="settings.networks"
        />
      </label>
      <p>开启前请在成员与权限中授权独立审批人。开启后修改本页设置也需审批。</p>
      <label class="check-line">
        <input type="checkbox" v-model="settings.restore" />
        正式恢复数据库需双人审批
      </label>
      <label class="check-line">
        <input type="checkbox" v-model="settings.members" />
        邀请成员与启停账户需双人审批
      </label>
      <div><button class="btn primary" @click="open('settings')">保存安全设置</button></div>
    </section>
    <section class="card">
      <div class="card-head">
        <h2 class="row">
          <History />
          最近登录记录
        </h2>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>时间</th>
              <th>登录方式</th>
              <th>地址</th>
              <th>设备</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in data.history" :key="v.id">
              <td>{{ time(v.at) }}</td>
              <td>{{ methods[v.method] }}</td>
              <td>{{ v.ip }}</td>
              <td class="device">{{ v.device }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
  <Modal
    ref="dialog"
    v-if="mode"
    :title="titles[mode]"
    :form-state="mode === 'show' ? undefined : [label, result, confirm, !!code]"
    :busy="busy"
    @close="open()"
  >
    <div v-if="mode === 'show'" class="stack">
      <p class="notice warn">只显示一次，请离线保存。每个恢复码只能使用一次。</p>
      <pre class="info-block">{{ codes.join('\n') }}</pre>
      <button class="btn" @click="dialog?.close()">已保存恢复码</button>
    </div>
    <form v-else class="stack" @submit.prevent="submit">
      <FormField v-if="mode === 'bind'" label="验证器名称">
        <input v-model.trim="label" required maxlength="36" placeholder="例如 办公电脑" />
      </FormField>
      <p v-else-if="label" style="overflow-wrap: anywhere">{{ label }}</p>
      <div v-if="mode === 'cdn' && cdn" class="info-block" style="overflow-wrap: anywhere">
        <b>{{ cdn.enabled ? cdn.ipHeader || 'X-Real-IP' : '关闭 IP 透传' }}</b>
        <p v-if="cdn.enabled">可信代理 · {{ cdn.proxy }}</p>
        <p>请确认管理端和组件域名使用相同的转发配置。</p>
      </div>
      <FormField v-if="mode === 'resolve'" label="处理结果">
        <input v-model.trim="result" required maxlength="120" />
      </FormField>
      <FormField v-if="mode === 'approve'" label="审批结果">
        <AdminSelect v-model="result" required>
          <option value="">请选择</option>
          <option value="approved">批准</option>
          <option value="rejected">拒绝</option>
        </AdminSelect>
      </FormField>
      <p v-if="mode === 'codes'" class="notice warn">将立即作废所有旧恢复码。</p>
      <FormField v-if="mode === 'remove'" label="输入完整编号以确认移除">
        <code style="overflow-wrap: anywhere">{{ id }}</code>
        <input v-model.trim="confirm" required />
      </FormField>
      <p v-if="mode === 'forget'" class="notice warn">
        现有会话保持登录。下次登录或执行敏感操作时需要重新验证。
      </p>
      <OTP
        ref="otp"
        :disabled="busy"
        v-if="!['resolve', 'revoke', 'forget'].includes(mode)"
        v-model="code"
      />
      <div v-if="error" class="notice danger">{{ error }}</div>
      <div class="form-actions">
        <button type="button" class="btn" :disabled="busy" @click="dialog?.requestDismiss()">取消</button>
        <button class="btn primary" :disabled="busy">确认{{ titles[mode] }}</button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.security .device {
  white-space: normal;
  min-width: 230px;
  max-width: 420px;
  overflow-wrap: anywhere;
}
.security .spread > div,
.security .spread > span {
  min-width: 0;
  overflow-wrap: anywhere;
  max-width: 100%;
}
.security p {
  font-size: 13px;
  line-height: 1.7;
}
@media (max-width: 760px) {
  .security .table-wrap tbody tr {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .security .table-wrap tbody tr td.device {
    grid-column: 1/-1;
    min-width: 0;
    text-align: left;
  }
  .security td[data-label] {
    grid-column: 1/-1;
    text-align: left !important;
  }
  .security td[data-label]::before {
    content: attr(data-label);
    color: var(--gray);
    margin-right: 10px;
  }
}
</style>
