<script setup lang="ts">
import FormField from './FormField.vue'
import { computed, ref } from 'vue'
import {
  Plus,
  Search,
  Globe2,
  Settings2,
  Copy,
  Check,
  KeyRound,
  ShieldCheck,
  CodeXml,
  TriangleAlert,
  FlaskConical,
  Ban,
  RotateCcw,
  Eye,
  EyeOff,
} from '@lucide/vue'
import { app, api, owner, canKey, refreshSites, copy, notify, time, errorText, type Site } from './app'
import Modal from './Modal.vue'
import Appearance from './Appearance.vue'
const otp = ref<InstanceType<typeof OTP>>()
const branded = ref<Site>()
import OTP from './OTP.vue'
import KeyList from './KeyList.vue'
const dialog = ref<InstanceType<typeof Modal>>()

const inspect = ref<Site>()
const starts = ref(''),
  overlap = ref(15),
  days = ref(90),
  permissions = ref<string[]>([])
const scopes = { challenges: '签发', siteverify: '核销', feedback: '业务反馈' }
const query = ref('')
const sites = computed(() =>
  app.sites.filter((s) =>
    [s.name, s.id, ...s.origins].join(' ').toLowerCase().includes(query.value.toLowerCase()),
  ),
)
const mode = ref<'create' | 'edit' | 'key' | 'revoke' | 'secret' | ''>('')
const current = ref<Site>()
const form = ref({ name: '', origins: '', actions: '', active: true })
const secret = ref(''),
  show = ref(false),
  code = ref(''),
  busy = ref(false),
  error = ref(''),
  copied = ref(false)
const labels = {
  create: '添加站点',
  edit: '编辑站点',
  key: '轮换密钥',
  revoke: '撤销密钥',
  secret: '保存接入密钥',
}
function open(next: typeof mode.value, s?: Site) {
  current.value = s
  starts.value = ''
  overlap.value = 15
  days.value = 90
  permissions.value = Object.keys(scopes)
  error.value = ''
  code.value = ''
  show.value = false
  copied.value = false
  secret.value = ''
  form.value = {
    name: s?.name || '',
    origins: s?.origins.join('\n') || '',
    actions: s?.actions.join(', ') || 'login, register',
    active: s?.active ?? true,
  }
  mode.value = next
}
function navigate(s: Site, tab: string) {
  app.selected = s.id
  location.hash = tab
}
function lines(raw: string) {
  return [
    ...new Set(
      raw
        .toLowerCase()
        .split(/[\s,，]+/)
        .filter(Boolean),
    ),
  ]
}
async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const s = current.value
    const fields = {
      name: form.value.name.trim(),
      origins: lines(form.value.origins),
      actions: lines(form.value.actions),
    }
    if (mode.value === 'create') {
      const result = await api<{ site: Site; secret: string }>('sites', fields)
      secret.value = result.secret
      current.value = result.site
      mode.value = 'secret'
    } else if (mode.value === 'edit' && s) {
      const overrides = Object.fromEntries(
        Object.entries(s.policy.overrides || {}).filter(([k]) => fields.actions.includes(k)),
      )
      await api('sites/' + s.id, {
        ...s,
        ...fields,
        code: code.value,
        policy: { ...s.policy, overrides },
        active: form.value.active,
      })
      await otp.value?.showSuccess()
      await dialog.value?.close()
      notify('站点配置已保存')
    } else if (s) {
      const result = await api<{ secret: string }>('sites/' + s.id + '/key', {
        code: code.value,
        revoke: mode.value === 'revoke',
        ...(mode.value === 'key'
          ? {
              starts: starts.value ? Date.parse(starts.value) / 1000 : 0,
              overlap: overlap.value * 60,
              days: days.value,
              permissions: permissions.value,
            }
          : {}),
      })
      await otp.value?.showSuccess()
      if (result.secret) {
        secret.value = result.secret
        mode.value = 'secret'
      } else {
        await dialog.value?.close()
        notify('密钥已撤销，站点已停用')
      }
    }
    await refreshSites()
  } catch (e) {
    otp.value?.showError(e)
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
async function saveKey() {
  if (!current.value) return
  try {
    await navigator.clipboard.writeText('POW_SITE=' + current.value.id + '\nPOW_SECRET=' + secret.value)
    copied.value = true
  } catch {
    error.value = '剪贴板不可用，请手动复制密钥'
  }
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>站点管理</h1>
      <p>管理允许嵌入组件的来源、业务动作与服务端密钥。</p>
    </div>
    <button v-if="owner" class="btn primary" @click="open('create')">
      <Plus />
      添加站点
    </button>
  </div>
  <section class="card">
    <div class="card-head">
      <h2>
        接入站点
        <span class="count">{{ app.sites.length }}</span>
      </h2>
      <div class="search">
        <Search />
        <input
          type="search"
          v-model="query"
          placeholder="搜索站点、域名或 Site Key"
          aria-label="搜索站点"
        />
      </div>
    </div>
    <div class="empty" v-if="!sites.length">
      <Globe2 />
      <b>{{ query ? '没找到匹配的站点' : '尚未添加站点' }}</b>
      <p>{{ query ? '换一个名称或域名试试。' : '添加站点后即可生成接入凭据。' }}</p>
    </div>
    <article v-for="s in sites" :key="s.id" class="site-item">
      <div class="spread wrap">
        <div class="row">
          <span class="site-mark">
            <FlaskConical v-if="s.id === 'local_demo'" />
            <Globe2 v-else />
          </span>
          <div>
            <div class="row">
              <h2>{{ s.name }}</h2>
              <span class="pill" :class="{ good: s.active }">
                <span class="dot" />
                {{ s.active ? '已启用' : '已停用' }}
              </span>
            </div>
            <div class="row small muted site-key">
              <span>Site Key</span>
              <code>{{ s.id }}</code>
              <button @click="copy(s.id)" aria-label="复制 Site Key"><Copy /></button>
            </div>
          </div>
        </div>
        <div class="tools">
          <button class="btn small" @click="navigate(s, 'policy')">
            <ShieldCheck />
            风控策略
          </button>
          <button v-if="s.id !== 'local_demo'" class="btn small" @click="navigate(s, 'guide')">
            <CodeXml />
            接入指南
          </button>
          <button v-if="owner" class="btn small" @click="branded = s">外观</button>
          <button v-if="owner" class="btn small" @click="open('edit', s)">
            <Settings2 />
            编辑
          </button>
        </div>
      </div>
      <div class="site-data">
        <div>
          <span>允许来源</span>
          <p v-for="v in s.origins" :key="v">{{ v }}</p>
        </div>
        <div>
          <span>业务动作</span>
          <div class="row wrap">
            <code v-for="a in s.actions" :key="a">{{ a }}</code>
          </div>
        </div>
        <div>
          <span>更新于</span>
          <p>{{ time(s.updated) }}</p>
        </div>
      </div>
      <div v-if="s.id === 'local_demo'" class="small muted">
        内置体验站仅用于本地演示。接入自己的业务请新建站点。
      </div>
      <div v-else class="spread wrap">
        <span class="muted small">策略版本 v{{ s.version }}</span>
        <div v-if="canKey" class="tools">
          <button class="link" @click="inspect = s">密钥记录</button>
          <button class="link" @click="open('key', s)">
            <RotateCcw />
            轮换密钥
          </button>
          <button class="link danger" @click="open('revoke', s)">
            <Ban />
            撤销密钥
          </button>
        </div>
      </div>
    </article>
  </section>
  <Modal v-if="inspect" :title="inspect.name + ' · 密钥记录'" large @close="inspect = undefined">
    <KeyList :site="inspect.id" />
  </Modal>
  <Appearance v-if="branded" :site="branded" @close="branded = undefined" />
  <Modal
    ref="dialog"
    v-if="mode"
    :title="labels[mode]"
    :form-state="
      mode === 'secret' ? undefined : [form, starts, overlap, days, [...permissions].sort(), !!code]
    "
    :busy="busy"
    @close="open('')"
  >
    <form @submit.prevent="submit" v-if="mode !== 'secret'" class="stack">
      <template v-if="mode === 'create' || mode === 'edit'">
        <FormField label="站点名称">
          <input v-model.trim="form.name" placeholder="例如 用户中心" maxlength="48" required />
        </FormField>
        <FormField label="允许来源">
          <textarea
            v-model="form.origins"
            :disabled="current?.id === 'local_demo'"
            required
            placeholder="https://app.example.com"
          ></textarea>
          <small>每行一个完整来源，包含协议和端口（如有）。不填路径或末尾斜杠。</small>
        </FormField>
        <FormField label="业务动作">
          <input
            v-model="form.actions"
            :disabled="current?.id === 'local_demo'"
            placeholder="login, register"
            required
          />
          <small>使用小写英文，多个动作以逗号分隔。</small>
        </FormField>
        <div v-if="mode === 'edit'" class="spread">
          <span>启用站点</span>
          <button
            class="switch"
            type="button"
            role="switch"
            aria-label="启用站点"
            :aria-checked="form.active"
            @click="form.active = !form.active"
          ></button>
        </div>
        <OTP ref="otp" :disabled="busy" v-if="mode === 'edit'" v-model="code" />
        <p v-if="mode === 'edit'" class="notice warn">
          保存后将更新策略版本，所有未完成的验证需要重新开始。
        </p>
      </template>
      <template v-else>
        <div class="notice warn">
          <TriangleAlert />
          {{
            mode === 'revoke'
              ? '撤销后该站点将停用，已有密钥将立即失效。恢复访问需要轮换密钥并重新启用站点。'
              : '新密钥仅显示一次。请在重叠期结束前切换业务服务，旧凭据不会延长原有效期。'
          }}
        </div>
        <div class="info-block">{{ current?.name }} · {{ current?.id }}</div>
        <template v-if="mode === 'key'">
          <label class="field">
            新密钥生效时间（本地时间，留空立即生效）
            <input type="datetime-local" v-model="starts" />
          </label>
          <div class="form-grid">
            <FormField label="重叠期（分钟）">
              <input type="number" min="0" max="1440" required v-model.number="overlap" />
            </FormField>
            <FormField label="有效天数（0 不限）">
              <input type="number" min="0" max="3650" required v-model.number="days" />
            </FormField>
          </div>
          <div class="tools">
            <b>接口权限</b>
            <label class="check-line" v-for="(title, k) in scopes" :key="k">
              <input type="checkbox" v-model="permissions" :value="k" />
              {{ title }}
            </label>
          </div>
          <p class="small">至少选择一项。立即生效且重叠期为 0 时，未完成的验证也会失效。</p>
        </template>
        <OTP ref="otp" :disabled="busy" v-model="code" />
      </template>
      <div v-if="error" class="notice danger">{{ error }}</div>
      <div class="form-actions">
        <button class="btn" type="button" :disabled="busy" @click="dialog?.requestDismiss()">取消</button>
        <button
          :class="['btn', mode === 'revoke' ? 'destructive' : 'primary']"
          :disabled="busy || (mode === 'key' && !permissions.length)"
        >
          {{ mode === 'edit' ? '保存修改' : labels[mode] }}
        </button>
      </div>
    </form>
    <div v-else class="stack">
      <div class="notice warn">
        <KeyRound />
        Secret Key 仅显示这一次。请存入业务服务器的密钥配置，切勿放入网页代码。
      </div>
      <div class="field">
        Site Key
        <code class="info-block">{{ current?.id }}</code>
      </div>
      <div class="field">
        <div class="spread">
          <span>Secret Key</span>
          <button class="link" @click="show = !show">
            <EyeOff v-if="show" />
            <Eye v-else />
            {{ show ? '隐藏' : '显示' }}
          </button>
        </div>
        <code class="info-block">{{ show ? secret : '••••••••••••••••••••••••••••' }}</code>
      </div>
      <div v-if="error" class="notice danger">{{ error }}</div>
      <div class="form-actions">
        <button class="btn" @click="saveKey">
          <Check v-if="copied" />
          <Copy v-else />
          {{ copied ? '已复制' : '复制两项配置' }}
        </button>
        <button class="btn primary" @click="dialog?.close()">已妥善保存</button>
      </div>
    </div>
  </Modal>
</template>
<style scoped>
.count {
  margin-left: 5px;
  background: var(--active);
  font-size: 12px;
  color: var(--brand);
  padding: 2px 7px;
  border-radius: 6px;
}
.search {
  position: relative;
  width: 242px;
  max-width: 100%;
}
.search input {
  font-size: 13px;
  height: 35px;
  padding-left: 36px;
}
.search svg {
  position: absolute;
  top: 9px;
  left: 12px;
  color: var(--soft);
}
.site-item {
  border-top: 1px solid var(--line);
  padding: 24px;
  display: grid;
  gap: 21px;
}
.site-mark {
  display: grid;
  place-items: center;
  border-radius: 12px;
  width: 45px;
  height: 45px;
  background: var(--active);
  color: var(--brand);
  border: 1px solid var(--blue-edge);
}
.site-mark svg {
  width: 23px;
  height: 23px;
}
.site-item h2 {
  font-size: 16px;
  overflow-wrap: anywhere;
}
.site-key {
  margin-top: 5px;
  gap: 8px;
  flex-wrap: wrap;
}
.site-key svg,
.link svg {
  height: 14px;
  width: 14px;
}
.site-key code {
  overflow-wrap: anywhere;
}
.site-data {
  display: grid;
  grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr) minmax(0, 0.7fr);
  gap: 18px;
  padding: 16px 18px;
  background: var(--inset);
  border-radius: 10px;
}
.site-data > div > span {
  font-size: 12px;
  color: var(--gray);
  display: block;
  margin-bottom: 5px;
}
.site-data p {
  font-size: 13px;
  overflow-wrap: anywhere;
  color: var(--dim);
}
.site-data code {
  color: var(--brand);
  font-size: 12px;
  background: var(--active);
  border: 1px solid var(--blue-edge);
  border-radius: 5px;
  padding: 2px 7px;
  overflow-wrap: anywhere;
}
@media (max-width: 790px) {
  .site-data {
    grid-template-columns: 1fr;
  }
  .site-item {
    padding: 16px;
  }
}
@media (max-width: 480px) {
  .site-mark {
    display: none;
  }
}
</style>
