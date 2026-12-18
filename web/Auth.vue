<script setup lang="ts">
import { onMounted, ref } from 'vue'
import OTP from './OTP.vue'
import QrcodeVue from 'qrcode.vue'
import { passkey } from './passkey'
import VersionBadge from './VersionBadge.vue'
import {
  ArrowRight,
  ArrowLeft,
  EyeOff,
  Eye,
  Copy,
  CircleAlert,
  LoaderCircle,
  LockKeyhole,
} from '@lucide/vue'
import { api, app, errorText } from './app'

const otp = ref<InstanceType<typeof OTP>>()
const props = defineProps<{ token: string }>()
const emit = defineEmits<{ done: [] }>()
const loginForm = ref<HTMLFormElement>()
const password = ref(''),
  code = ref(''),
  name = ref(app.recovery ? '' : app.setup ? 'admin' : ''),
  visible = ref(false),
  busy = ref(false),
  error = ref(''),
  copied = ref(false)
const current = location.origin
const adminOrigin = ref(app.adminOrigin || current)
const origin = ref(app.origin || current)
const proxy = ref(app.proxy)
const setupPassword = ref('')
const insecure =
  location.protocol === 'http:' && !['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname)
const invite = ref<{ token?: string; secret: string; uri: string; name: string } | null>(null)
onMounted(async () => {
  if (app.setup || !props.token) return
  busy.value = true
  try {
    invite.value = await api('enroll', { token: props.token })
    name.value = invite.value!.name
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
})
function back() {
  invite.value = null
  code.value = ''
  error.value = ''
  copied.value = false
}
async function withKey() {
  busy.value = true
  error.value = ''
  try {
    await passkey()
    emit('done')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
function submitLoginOnComplete() {
  if (app.setup || invite.value || busy.value || !name.value || !password.value) return
  loginForm.value?.requestSubmit()
}
async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const form = { password: password.value, code: code.value, name: name.value }
    if (app.setup) {
      const settings = {
        name: name.value,
        origin: origin.value,
        adminOrigin: adminOrigin.value,
        proxy: proxy.value,
        setupPassword: setupPassword.value,
      }
      if (!invite.value) {
        invite.value = await api('setup/enroll', settings)
        return
      }
      const result = await api<{ redirect?: string }>('setup', {
        ...form,
        ...settings,
        token: invite.value.token,
      })
      setupPassword.value = ''
      if (result.redirect) {
        location.replace(result.redirect)
        return
      }
    } else if (invite.value) await api('register', { ...form, token: props.token })
    else {
      await api('login', form)
      if (form.code.length === 6) await otp.value?.showSuccess()
    }
    password.value = ''
    code.value = ''
    emit('done')
  } catch (e) {
    otp.value?.showError(e, !app.setup && !invite.value)
    error.value = errorText(e)
    code.value = ''
  } finally {
    busy.value = false
  }
}
async function copyKey() {
  if (!invite.value) return
  try {
    await navigator.clipboard.writeText(invite.value.secret)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    error.value = '请展开下方的设置密钥并手动复制'
  }
}
</script>
<template>
  <div class="login-page">
    <div class="login-art">
      <div class="brand">
        <img src="/mark.svg" alt="" />
        ProofGate
      </div>
      <div class="art-inner">
        <svg viewBox="0 0 560 410" fill="none" aria-hidden="true">
          <defs>
            <linearGradient id="pane" x1="0" y1="0" x2=".8" y2="1">
              <stop stop-color="#bcd4ff" stop-opacity=".76" />
              <stop offset="1" stop-color="#3f6dff" stop-opacity=".68" />
            </linearGradient>
            <linearGradient id="edge">
              <stop stop-color="#82a6ff" />
              <stop offset=".45" stop-color="white" />
              <stop offset="1" stop-color="#78e2ff" />
            </linearGradient>
            <pattern id="mesh" patternUnits="userSpaceOnUse" width="28" height="16">
              <path d="m0 0 28 16m0-16L0 16" stroke="#96caff" stroke-opacity=".22" stroke-width=".8" />
            </pattern>
          </defs>
          <path
            d="M0 44 560 353M560 44 0 353m0-155L280 353l280-155M280 0v410"
            stroke="#9ecbff"
            stroke-dasharray="3 6"
            opacity=".5"
          />
          <g v-for="i in 4" :key="i" :transform="'translate(0 ' + (4 - i) * 36 + ')'">
            <path
              d="M122 169v12q0 7 12 13l131 71q15 8 30 0l131-71q12-6 12-13v-12L280 239z"
              fill="#3260f7"
              stroke="#99bdff"
            />
            <path
              d="M266 83q14-7 28 0l134 73q21 12 0 23l-134 73q-14 7-28 0l-134-73q-21-11 0-23z"
              :fill="i === 4 ? 'url(#pane)' : '#1c46b8'"
              stroke="url(#edge)"
              stroke-width="1.8"
            />
            <path
              d="M266 83q14-7 28 0l134 73q21 12 0 23l-134 73q-14 7-28 0l-134-73q-21-11 0-23z"
              fill="url(#mesh)"
            />
            <path d="m329 236 29-16" stroke="#6affdc" stroke-width="4" stroke-linecap="round" />
          </g>
          <path d="m280 108 96 53v17l-96 53-96-53v-17z" fill="#1d4ef2" stroke="#a5caff" />
          <path d="m280 108 96 53-96 53-96-53z" fill="#edf6ff" />
          <path
            class="art-check"
            pathLength="1"
            d="m244 162 27 14 47-28"
            stroke="#315df1"
            stroke-width="12"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <g fill="#cbeeff">
            <circle cx="81" cy="89" r="4" />
            <circle cx="478" cy="89" r="4" />
            <circle cx="479" cy="308" r="4" />
            <circle cx="81" cy="308" r="4" />
          </g>
        </svg>
        <h2>工作量证明验证平台</h2>
        <p>管理站点、风控策略与验证数据</p>
      </div>
      <span class="art-status">
        <span class="dot"></span>
        ProofGate &nbsp; / &nbsp; Console
      </span>
    </div>
    <div class="login-side">
      <a v-if="app.demo" :href="app.origin" class="row return">
        <ArrowLeft />
        返回演示
      </a>
      <div class="login-box">
        <div class="brand">
          <img src="/mark.svg" alt="" />
          ProofGate
        </div>
        <div class="auth-icon"><LockKeyhole /></div>
        <div class="row wrap">
          <h1>
            {{
              app.recovery
                ? '恢复管理员'
                : invite
                  ? '设置管理员账户'
                  : app.setup
                    ? '初始化控制台'
                    : '登录控制台'
            }}
          </h1>
          <VersionBadge />
        </div>
        <div role="alert" v-if="error" class="notice danger">
          <CircleAlert />
          {{ error }}
        </div>
        <div v-if="!app.setup && props.token && !invite && busy" class="row muted">
          <LoaderCircle class="spin" />
          正在读取邀请信息
        </div>
        <form v-else-if="app.setup && !invite" class="stack" @submit.prevent="submit">
          <p>第 1 步，共 2 步 · 确认访问地址与管理员账号</p>
          <div v-if="app.recovery" class="notice danger">
            完成后将停用所有旧账号并清除会话，请使用新的账号。
          </div>
          <div v-else-if="!app.protected" class="setup-help">
            首位完成设置的人将获得管理员权限。安装期间请限制访问来源。
          </div>
          <div v-if="insecure" class="notice danger">
            当前 HTTP 连接会明文传输密码和验证器密钥。公网部署请通过 HTTPS 访问，验证组件也需要安全连接。
          </div>
          <label class="field">
            管理地址
            <input v-model.trim="adminOrigin" type="url" required :readonly="!!app.adminOrigin" />
            <span class="small">安装后仅允许已确认的地址。修改管理地址后请在新地址登录。</span>
          </label>
          <template v-if="!app.recovery">
            <label class="field">
              组件地址
              <input type="url" v-model.trim="origin" :readonly="!!app.origin" required />
              <span class="small">默认使用当前地址，独立域名请填写完整来源，不含路径。</span>
            </label>
            <label class="field">
              可信反向代理 IP（可选）
              <input
                v-model.trim="proxy"
                :readonly="!!app.proxy"
                placeholder="直连留空，同机代理通常为 127.0.0.1"
              />
            </label>
          </template>
          <label class="field">
            管理员账号
            <input v-model.trim="name" autocomplete="username" required minlength="3" maxlength="40" />
          </label>
          <label v-if="app.protected" class="field">
            安装密码
            <input type="password" v-model="setupPassword" required autocomplete="off" />
          </label>
          <button class="btn primary big" :disabled="busy">
            下一步
            <LoaderCircle class="spin" v-if="busy" />
            <ArrowRight v-else />
          </button>
        </form>
        <form v-else ref="loginForm" class="stack" @submit.prevent="submit">
          <button v-if="app.setup" type="button" class="link" @click="back">
            <ArrowLeft />
            第 2 步，共 2 步 · 返回修改配置
          </button>
          <p v-if="invite">
            账号
            <strong>{{ name }}</strong>
            ，请用身份验证器扫码绑定动态口令。
          </p>
          <p v-else>使用管理员账户和身份验证器登录。</p>
          <div v-if="invite" class="enroll">
            <QrcodeVue :value="invite.uri" :size="126" level="M" render-as="svg" />
            <div>
              <b>添加 TOTP 账户</b>
              <p>不方便扫码时可手动添加设置密钥。</p>
              <button type="button" @click="copyKey" class="link">
                <Copy />
                {{ copied ? '已复制' : '复制设置密钥' }}
              </button>
              <details>
                <summary>显示密钥</summary>
                <code>{{ invite.secret }}</code>
              </details>
            </div>
          </div>
          <label v-else class="field">
            账号
            <input
              v-model.trim="name"
              :disabled="busy"
              autocomplete="username"
              placeholder="输入管理员账号"
              required
            />
          </label>
          <label class="field">
            {{ invite ? '设置密码' : '密码' }}
            <span class="password-input">
              <input
                v-model="password"
                :disabled="busy"
                :type="visible ? 'text' : 'password'"
                :autocomplete="invite ? 'new-password' : 'current-password'"
                :placeholder="invite ? '至少 12 个字符' : '输入登录密码'"
                :minlength="invite ? 12 : 1"
                required
              />
              <button
                type="button"
                :disabled="busy"
                @click="visible = !visible"
                :aria-label="visible ? '隐藏密码' : '显示密码'"
              >
                <EyeOff v-if="visible" />
                <Eye v-else />
              </button>
            </span>
          </label>
          <OTP
            ref="otp"
            v-model="code"
            :disabled="busy"
            :otp-only="!!invite"
            @complete="submitLoginOnComplete"
          />
          <button class="btn primary big" :disabled="busy">
            <LoaderCircle class="spin" v-if="busy" />
            {{ invite ? '完成设置' : '登录' }}
            <ArrowRight v-if="!busy" />
          </button>
          <button type="button" v-if="!invite" class="btn big" @click="withKey" :disabled="busy">
            使用通行密钥登录
          </button>
        </form>
      </div>
    </div>
  </div>
</template>

<style scoped>
.login-page {
  min-height: 100dvh;
  background: white;
  display: grid;
  grid-template-columns: minmax(380px, 44%) auto;
}
.login-art {
  position: relative;
  isolation: isolate;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  justify-content: space-between;
  padding: 44px 9%;
  background: radial-gradient(ellipse at 73% 45%, #315edf 0%, #193f9e 42%, #102866 75%, #101f4c 100%);
  color: white;
}
.login-art:before {
  position: absolute;
  inset: 0;
  content: '';
  z-index: -1;
  background-image: radial-gradient(#b3d7ff35 1px, transparent 1px);
  background-size: 24px 24px;
  mask-image: linear-gradient(transparent, #fff, transparent);
}
.login-art .brand {
  color: white;
  font-size: 24px;
}
.login-art .brand img {
  filter: brightness(0) invert(1);
}
.art-inner {
  align-self: center;
  text-align: center;
  width: min(100%, 580px);
  padding-bottom: 9%;
}
.art-inner svg {
  width: 108%;
  margin-left: -4%;
  display: block;
  margin-bottom: 5%;
  animation: rise 360ms var(--ease-out);
}
.art-check {
  stroke-dasharray: 1;
  animation: draw-check 320ms 160ms var(--ease-out) backwards;
}
.login-box form {
  animation: rise var(--settle) var(--ease-out);
}
.art-inner h2 {
  font-size: clamp(23px, 2.15vw, 34px);
  letter-spacing: 0.04em;
  margin-bottom: 12px;
}
.art-inner p {
  color: #c7d7ff;
  letter-spacing: 0.05em;
  font-size: 15px;
}
.art-status {
  color: #a7bdf9;
  display: flex;
  gap: 10px;
  align-items: center;
  font-size: 12px;
}
.art-status .dot {
  color: #50dfbe;
}
.login-side {
  padding: 86px 48px 58px;
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
}
.return {
  position: absolute;
  top: 33px;
  right: 40px;
  color: var(--gray);
  font-size: 13px;
}
.login-box {
  width: min(100%, 388px);
  display: grid;
  gap: 20px;
  min-width: 0;
}
.login-box > .brand {
  display: none;
}
.login-box h1 {
  font-size: 28px;
}
.auth-icon {
  color: var(--primary);
  background: #eef3ff;
  border-radius: 13px;
  width: 48px;
  height: 48px;
  display: grid;
  place-items: center;
}
.auth-icon svg {
  width: 24px;
  height: 24px;
}
.login-box form {
  gap: 21px;
}
.login-box form > p {
  margin-top: -12px;
}
.login-box .field {
  font-size: 14px;
}
.login-box input {
  height: 45px !important;
}
.password-input {
  position: relative;
}
.password-input input {
  padding-right: 44px !important;
}
.password-input button {
  position: absolute;
  right: 14px;
  top: 12px;
  color: var(--gray);
}
.login-box .primary {
  margin-top: 6px;
}
.enroll {
  display: flex;
  align-items: center;
  gap: 18px;
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 16px 18px;
  font-size: 13px;
  line-height: 1.8;
}
.enroll svg {
  flex: none;
}
.enroll p {
  font-size: 12px;
  margin-block: 4px;
}
.enroll details {
  font-size: 12px;
  overflow-wrap: anywhere;
}
.enroll summary {
  cursor: pointer;
  color: var(--gray);
}
.setup-help {
  padding: 20px;
  gap: 10px;
  background: var(--canvas);
  border-radius: 10px;
  font-size: 13px;
}
@media (max-width: 780px) {
  .login-art,
  .auth-icon {
    display: none;
  }
  .login-box > .brand {
    display: flex;
    margin-bottom: 12px;
  }
  .login-page {
    display: block;
  }
  .login-side {
    min-height: 100dvh;
    padding: 80px 24px;
  }
  .return {
    right: 24px;
    top: 26px;
  }
  .enroll {
    flex-wrap: wrap;
    justify-content: center;
  }
}
</style>
