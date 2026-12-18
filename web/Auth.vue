<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import FormField from './FormField.vue'
import { computed, onMounted, ref, watch } from 'vue'
import OTP from './OTP.vue'
import PasswordField from './PasswordField.vue'
import QrcodeVue from 'qrcode.vue'
import { passkey } from './passkey'
import { ipHeaders } from './cdn'
import VersionBadge from './VersionBadge.vue'
import { ArrowRight, ArrowLeft, Check, Fingerprint, Copy, CircleAlert, LockKeyhole } from '@lucide/vue'
import { api, APIError, app, errorText } from './app'

const otp = ref<InstanceType<typeof OTP>>()
const props = defineProps<{ token: string }>()
const emit = defineEmits<{ done: [] }>()
const loginForm = ref<HTMLFormElement>()
const password = ref(''),
  code = ref(''),
  name = ref(app.recovery ? '' : app.setup ? 'admin' : ''),
  busy = ref(false),
  error = ref(''),
  copied = ref(false)
const current = location.origin
const adminOrigin = ref(app.adminOrigin || current)
const origin = ref(app.origin || current)
const proxy = ref(app.proxy)
const ipHeader = ref(app.ipHeader)
const setupPassword = ref('')
const insecure =
  location.protocol === 'http:' && !['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname)
const remembered = computed(
  () => !!app.trustedName && name.value.toLowerCase() === app.trustedName.toLowerCase(),
)
const trustDevice = ref(false)
const useTrust = computed(() => remembered.value && trustDevice.value && !app.setup && !props.token)
watch(remembered, (known) => {
  trustDevice.value = known
  code.value = ''
})
watch(useTrust, () => (code.value = ''))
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
        ipHeader: proxy.value ? ipHeader.value : '',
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
      await api('login', { ...form, trustDevice: trustDevice.value })
      if (form.code.length === 6) await otp.value?.showSuccess()
    }
    password.value = ''
    code.value = ''
    emit('done')
  } catch (e) {
    if (useTrust.value && e instanceof APIError && e.code === 'access_denied') {
      // A mistyped password should not turn off a still-valid device.
      const state = await api<{ trustedName?: string }>('session').catch(() => null)
      if (state) app.trustedName = state.trustedName || ''
    }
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
      <div class="login-box" :aria-busy="busy">
        <div class="brand">
          <img src="/mark.svg" alt="" />
          ProofGate
        </div>
        <div class="row auth-heading">
          <div class="auth-icon"><LockKeyhole /></div>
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
        <ol v-if="app.setup" class="setup-steps" aria-label="初始化步骤">
          <li :aria-current="!invite ? 'step' : undefined" :class="{ done: invite }">
            <span class="step-marker">
              <Check v-if="invite" />
              <template v-else>1</template>
            </span>
            访问配置
          </li>
          <li :aria-current="invite ? 'step' : undefined">
            <span class="step-marker">2</span>
            账户安全
          </li>
        </ol>
        <LoadingStatus v-if="!app.setup && props.token && !invite && busy">正在读取邀请信息</LoadingStatus>
        <form v-else-if="app.setup && !invite" class="card stack" @submit.prevent="submit">
          <div v-if="app.recovery" class="notice danger">
            完成后将停用所有旧账号并清除会话，请使用新的账号。
          </div>
          <div v-else-if="!app.protected" class="notice warn">
            首位完成设置的人将获得管理员权限。安装期间请限制访问来源。
          </div>
          <div v-if="insecure" class="notice danger">
            当前 HTTP 连接会明文传输密码和验证器密钥。公网部署请通过 HTTPS 访问，验证组件也需要安全连接。
          </div>
          <FormField label="管理地址">
            <input v-model.trim="adminOrigin" type="url" required :readonly="!!app.adminOrigin" />
            <span class="small">安装后仅允许已确认的地址。修改管理地址后请在新地址登录。</span>
          </FormField>
          <template v-if="!app.recovery">
            <FormField label="组件地址">
              <input type="url" v-model.trim="origin" :readonly="!!app.origin" required />
              <span class="small">默认使用当前地址，独立域名请填写完整来源，不含路径。</span>
            </FormField>
            <label class="field">
              可信代理或 CDN 网段（可选）
              <textarea
                v-model.trim="proxy"
                :readonly="!!app.proxy"
                rows="2"
                placeholder="直连留空，多个 IP 或 CIDR 用逗号或换行分隔"
              ></textarea>
              <small>仅填写实际代理的回源地址。同机 Nginx 通常为 127.0.0.1。</small>
            </label>
            <label v-if="proxy" class="field">
              客户端 IP 请求头
              <input
                v-model.trim="ipHeader"
                :readonly="!!app.ipHeader"
                list="ip-headers"
                autocomplete="off"
                placeholder="默认 X-Real-IP"
                maxlength="64"
              />
              <datalist id="ip-headers">
                <option v-for="header in ipHeaders" :key="header" :value="header" />
              </datalist>
              <small>选择或输入代理写入的请求头。多级代理可使用 X-Forwarded-For。</small>
            </label>
          </template>
          <FormField label="管理员账号">
            <input v-model.trim="name" autocomplete="username" required minlength="3" maxlength="40" />
          </FormField>
          <PasswordField v-if="app.protected" label="安装密码" v-model="setupPassword" autocomplete="off" />
          <button class="btn primary big" :disabled="busy">
            下一步
            <LoadingStatus v-if="busy" aria-label="正在提交" />
            <ArrowRight v-else />
          </button>
        </form>
        <form v-else ref="loginForm" class="card stack" @submit.prevent="submit">
          <button v-if="app.setup" type="button" class="link" @click="back">
            <ArrowLeft />
            返回修改配置
          </button>
          <p v-if="invite">
            账号
            <strong>{{ name }}</strong>
            ，请用身份验证器扫码绑定动态口令。
          </p>
          <template v-else>
            <button type="button" class="btn passkey" @click="withKey" :disabled="busy">
              <Fingerprint />
              使用通行密钥登录
            </button>
            <div class="method-divider">或</div>
          </template>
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
              autocapitalize="none"
              :spellcheck="false"
              placeholder="输入管理员账号"
              required
            />
          </label>
          <PasswordField
            v-model="password"
            :label="invite ? '设置密码' : '密码'"
            :disabled="busy"
            :autocomplete="invite ? 'new-password' : 'current-password'"
            :placeholder="invite ? '至少 12 个字符' : '输入登录密码'"
            :minlength="invite ? 12 : 1"
          />
          <div v-if="!app.setup && !props.token" class="trust-choice">
            <label class="spread">
              信任此设备 30 天
              <input
                class="switch"
                type="checkbox"
                role="switch"
                v-model="trustDevice"
                :disabled="busy || insecure"
                aria-describedby="trust-help"
              />
            </label>
            <p id="trust-help" class="small">
              <template v-if="insecure">请使用 HTTPS 或本机地址启用设备信任。</template>
              <template v-else-if="useTrust">
                此浏览器已受信任。输入密码即可登录，敏感操作免动态口令。
              </template>
              <template v-else-if="remembered">本次验证成功后将取消此设备的信任。</template>
              <template v-else>
                本次验证后，此浏览器登录和敏感操作免动态口令。请仅在私人设备上开启。
              </template>
            </p>
          </div>
          <OTP
            v-if="!useTrust"
            login
            ref="otp"
            v-model="code"
            :disabled="busy"
            :otp-only="!!invite"
            @complete="submitLoginOnComplete"
          />
          <button type="submit" class="btn primary big" :disabled="busy">
            <LoadingStatus v-if="busy" aria-label="正在提交" />
            {{ invite ? '完成设置' : '登录' }}
          </button>
        </form>
      </div>
    </div>
  </div>
</template>

<style scoped>
.trust-choice {
  display: grid;
  gap: 5px;
}
.trust-choice label {
  cursor: pointer;
  font-weight: 500;
}
.login-page {
  min-height: 100dvh;
  background: var(--canvas);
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
  padding: 76px 40px 48px;
  min-width: 0;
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
  width: min(100%, 392px);
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 18px;
  min-width: 0;
}
.login-box > .brand {
  display: none;
}
.auth-heading {
  gap: 12px;
}
.login-box h1 {
  font-size: 24px;
}
.auth-icon {
  color: var(--brand);
  background: var(--active);
  border: 1px solid var(--blue-edge);
  border-radius: 12px;
  width: 40px;
  height: 40px;
  display: grid;
  place-items: center;
}
.auth-icon svg {
  width: 20px;
  height: 20px;
}
.login-box form {
  --control-height: 39px;
  gap: 15px;
  padding: 22px;
  grid-template-columns: minmax(0, 1fr);
}
.login-box .passkey {
  border-radius: var(--control-radius);
  background: var(--input);
  border-color: var(--edge);
}
.passkey svg {
  color: var(--brand);
  width: 19px;
  height: 19px;
}
.method-divider {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: -3px 0;
  color: var(--gray);
  font-size: 12px;
}
.method-divider::before,
.method-divider::after {
  content: '';
  flex: 1;
  height: 1px;
  background: var(--line);
}
.setup-steps {
  display: flex;
  list-style: none;
  padding: 0;
  margin: 4px 0;
}
.setup-steps li {
  display: grid;
  justify-items: center;
  gap: 6px;
  flex: 1;
  position: relative;
  font-size: 12px;
  color: var(--gray);
}
.setup-steps li[aria-current] {
  color: var(--fg);
  font-weight: 600;
}
.setup-steps li:first-child::after {
  content: '';
  position: absolute;
  top: 13px;
  left: calc(50% + 20px);
  width: calc(100% - 40px);
  height: 2px;
  background: var(--edge);
}
.setup-steps li.done::after {
  background: var(--primary);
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
.enroll > div {
  min-width: 0;
}
.enroll svg {
  flex: none;
}
.enroll > svg {
  background: white;
  border: 6px solid white;
  border-radius: 6px;
  box-sizing: content-box;
}
.enroll p {
  font-size: 12px;
  margin-block: 4px;
}
.enroll details {
  font-size: 12px;
  overflow-wrap: anywhere;
}
@media (max-width: 900px) {
  .enroll {
    flex-wrap: wrap;
    justify-content: center;
  }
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
    padding: 64px 16px 32px;
  }
  .return {
    right: 24px;
    top: 26px;
  }
  .login-box form {
    padding: 18px;
  }
  .login-box h1 {
    font-size: 22px;
  }
}
</style>
