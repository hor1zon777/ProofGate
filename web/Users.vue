<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import FormField from './FormField.vue'
import { ref, onMounted } from 'vue'
import { UserPlus, Copy, Check, Users, KeyRound } from '@lucide/vue'
import { api, app, roleName, roleGrants, notify, siteLabel, time, errorText, type User } from './app'
import Modal from './Modal.vue'
import OTP from './OTP.vue'
const dialog = ref<InstanceType<typeof Modal>>()

type Member = User & { active: number; last_login: number; expires: number }
const otp = ref<InstanceType<typeof OTP>>()
const list = ref<Member[]>([]),
  error = ref(''),
  formError = ref(''),
  busy = ref(false),
  mode = ref(''),
  copied = ref(false)
const member = ref<Member>(),
  link = ref('')
const name = ref(''),
  code = ref(''),
  role = ref('reader'),
  grants = ref<string[]>([]),
  target = ref('')
const loading = ref(true)
async function load() {
  loading.value = true
  try {
    list.value = await api('users')
    error.value = ''
  } catch (e) {
    error.value = errorText(e)
  } finally {
    loading.value = false
  }
}
function open(m: string, u?: Member) {
  error.value = formError.value = link.value = name.value = code.value = ''
  copied.value = false
  mode.value = m
  member.value = u
  role.value = app.sites.length ? 'reader' : 'backup'
  target.value = app.sites[0]?.id || ''
  grants.value = []
}
async function submit() {
  if (busy.value) return
  busy.value = true
  formError.value = ''
  try {
    if (mode.value === 'invite') {
      const body = {
        name: name.value,
        role: role.value,
        grants: grants.value,
        site: target.value,
        code: code.value,
      }
      const v = await api<{ link: string }>('users/invite', body)
      await otp.value?.showSuccess()
      link.value = v.link
      mode.value = 'result'
    } else if (member.value) {
      const m = member.value
      await api(
        'users/' + m.id + (m.active === -1 ? '/revoke' : '/toggle'),
        m.active === -1 ? {} : { code: code.value, active: !m.active },
      )
      await otp.value?.showSuccess()
      await dialog.value?.close()
      notify('成员状态已更新')
    }
    await load()
  } catch (e) {
    otp.value?.showError(e)
    formError.value = errorText(e)
  } finally {
    busy.value = false
  }
}
async function copyLink() {
  try {
    await navigator.clipboard.writeText(link.value)
    copied.value = true
  } catch {
    formError.value = '请手动复制邀请链接'
  }
}
onMounted(load)
</script>
<template>
  <div class="page-head">
    <div>
      <h1>成员与权限</h1>
      <p>为指定站点分配权限，或单独授权平台备份操作。</p>
    </div>
    <button class="btn primary" @click="open('invite')">
      <UserPlus />
      邀请成员
    </button>
  </div>
  <div class="stack">
    <div v-if="error" class="notice danger">{{ error }}</div>
    <section class="card" :aria-busy="loading">
      <div class="card-head">
        <h2 class="row">
          <Users />
          团队成员
        </h2>
        <span class="pill good">强制双重认证</span>
      </div>
      <LoadingStatus v-if="loading && !list.length" class="empty">正在读取成员</LoadingStatus>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>账号</th>
              <th>角色</th>
              <th>权限范围</th>
              <th>状态</th>
              <th>最近登录</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in list" :key="u.name">
              <td>
                <b>{{ u.name }}</b>
                <small v-if="u.id === app.user?.id">当前账号</small>
              </td>
              <td>{{ roleName[u.role] }}</td>
              <td
                v-if="u.role === 'backup'"
                style="white-space: normal; min-width: 160px; max-width: 260px"
              >
                {{
                  u.grants
                    .split(',')
                    .map((g) => roleGrants[g])
                    .join('、')
                }}
              </td>
              <td v-else>{{ u.role === 'owner' ? '全部站点' : siteLabel(u.site) }}</td>
              <td>
                <span class="pill" :class="u.active === 1 ? 'good' : u.active === -1 ? 'warn' : ''">
                  {{ u.active === 1 ? '已启用' : u.active === -1 ? '待接受' : '已停用' }}
                </span>
              </td>
              <td>{{ u.active === -1 ? time(u.expires) + ' 到期' : time(u.last_login) }}</td>
              <td>
                <button
                  v-if="u.role !== 'owner'"
                  class="link"
                  :class="{ danger: u.active !== 0 }"
                  @click="open('toggle', u)"
                >
                  {{ u.active === -1 ? '撤回邀请' : u.active ? '停用' : '启用' }}
                </button>
                <span v-else>—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <div class="notice">
      <KeyRound />
      站点只读成员可以查看本站数据。策略编辑可发布风控策略和维护封禁。密钥管理可轮换或撤销本站密钥。所有成员需独立绑定验证器。
    </div>
  </div>
  <Modal
    ref="dialog"
    v-if="mode"
    :title="mode === 'invite' ? '邀请成员' : mode === 'result' ? '邀请链接已生成' : '更改成员状态'"
    :busy="busy"
    :form-state="mode === 'result' ? undefined : [name, role, target, grants, !!code]"
    @close="open('')"
  >
    <form class="stack" @submit.prevent="submit">
      <template v-if="mode === 'invite'">
        <FormField label="账号">
          <input v-model.trim="name" placeholder="3 至 40 个字符" minlength="3" maxlength="40" required />
        </FormField>
        <label class="field">
          角色
          <AdminSelect v-model="role">
            <option v-if="app.sites.length" value="reader">站点只读</option>
            <option v-if="app.sites.length" value="operator">策略编辑</option>
            <option v-if="app.sites.length" value="key">密钥管理</option>
            <option value="backup">备份管理员</option>
          </AdminSelect>
        </label>
        <label class="field" v-if="role !== 'backup'">
          授权站点
          <AdminSelect v-model="target">
            <option v-for="s in app.sites" :key="s.id" :value="s.id">{{ s.name }}</option>
          </AdminSelect>
        </label>
        <template v-else>
          <div class="notice warn">
            备份包含所有站点的数据，请谨慎授予导出和恢复权限。默认仅允许查看与校验。
          </div>
          <div class="form-grid">
            <template v-for="(label, key) in roleGrants" :key="key">
              <label v-if="key !== 'list'" class="check-line">
                <input v-model="grants" type="checkbox" :value="key" />
                {{ label }}
              </label>
            </template>
          </div>
        </template>
        <OTP ref="otp" :disabled="busy" v-model="code" />
      </template>
      <template v-else-if="mode === 'toggle' && member">
        <div class="notice warn">
          确认{{ member.active === -1 ? '撤回邀请' : member.active ? '停用账户' : '启用账户' }}
          {{ member.name }} 吗？{{ member.active === 1 ? '该用户将在所有设备退出登录。' : '' }}
        </div>
        <OTP ref="otp" :disabled="busy" v-if="member.active !== -1" v-model="code" />
      </template>
      <template v-else>
        <div class="notice warn">
          链接仅显示一次，有效期为 30 分钟。请通过安全渠道交给 {{ name }} 本人。
        </div>
        <code class="info-block">{{ link }}</code>
      </template>
      <div class="notice danger" v-if="formError">{{ formError }}</div>
      <div class="form-actions">
        <button class="btn" type="button" :disabled="busy" @click="dialog?.requestDismiss()">
          {{ mode === 'result' ? '关闭' : '取消' }}
        </button>
        <button class="btn primary" v-if="mode !== 'result'" :disabled="busy">
          {{ mode === 'invite' ? '生成邀请链接' : '确认更改' }}
        </button>
        <button v-else type="button" class="btn primary" @click="copyLink">
          <Check v-if="copied" />
          <Copy v-else />
          {{ copied ? '已复制' : '复制链接' }}
        </button>
      </div>
    </form>
  </Modal>
</template>
