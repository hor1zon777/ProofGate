<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import FormField from './FormField.vue'
import { onMounted, ref } from 'vue'
import { Vault, ShieldCheck, FileDown, Clock3, KeyRound } from '@lucide/vue'
import { api, response, errorText, notify, time } from './app'
import { usePageForm } from './pageChanges'
import KeyList from './KeyList.vue'
import Modal from './Modal.vue'
import OTP from './OTP.vue'
const dialog = ref<InstanceType<typeof Modal>>()

type Status = {
  private: boolean
  files: number
  online: number
  check: { at: number; database: boolean; audit: boolean; detail: string }
  retention: { online: number; copies: number; months: number }
}
const otp = ref<InstanceType<typeof OTP>>()
const info = ref<Status>(),
  error = ref(''),
  mode = ref(''),
  busy = ref(false),
  code = ref(''),
  purpose = ref('challenge'),
  starts = ref(''),
  overlap = ref(5),
  revoke = ref(false),
  confirm = ref(''),
  revision = ref(0)
const titles: Record<string, string> = {
  rotation: '轮换内部密钥',
  retention: '调整保留期限',
  audit: '导出审计摘要',
  events: '导出验证日志',
}
const names: Record<string, string> = {
  challenge: '挑战签名',
  verify: '票据核销',
  archive: '备份加密',
  audit: '审计签名',
  field: '敏感字段加密',
}
const retentionForm = usePageForm<Status['retention']>()
const { values: retention } = retentionForm
defineExpose({ leave: retentionForm.leave })
async function load(check = false) {
  busy.value = true
  error.value = ''
  try {
    info.value = check ? await api<Status>('protection/check', {}) : await api<Status>('protection')
    retentionForm.load(info.value.retention)
    if (check) notify('完整性校验已完成')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
onMounted(() => load())
function open(action = '') {
  mode.value = action
  purpose.value = 'challenge'
  code.value = confirm.value = error.value = starts.value = ''
  revoke.value = false
  overlap.value = 5
}
async function submit() {
  if (busy.value) return
  if (!info.value) return
  busy.value = true
  error.value = ''
  try {
    const auth = { code: code.value }
    let message = '已开始下载导出文件'
    if (mode.value === 'rotation') {
      await api('keys', {
        ...auth,
        purpose: purpose.value,
        revoke: revoke.value,
        starts: !revoke.value && starts.value ? Date.parse(starts.value) / 1000 : 0,
        overlap: !revoke.value && ['challenge', 'verify'].includes(purpose.value) ? overlap.value * 60 : 0,
      })
      revision.value++
      message = '内部密钥版本已更新'
    } else if (mode.value === 'retention') {
      await api('protection/retention', {
        ...auth,
        retention: retention.value,
        confirm: confirm.value,
      })
      retentionForm.markSaved()
      message = '保留设置已更新'
    } else {
      const r = await response('protection/export', { ...auth, kind: mode.value })
      const link = document.createElement('a')
      link.href = URL.createObjectURL(await r.blob())
      link.download = 'proofgate-' + mode.value + '.json'
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 10000)
    }
    await otp.value?.showSuccess()
    await dialog.value?.close()
    notify(message)
    await load()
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
      <h1>密钥与数据保护</h1>
      <p>检查存储和审计完整性，管理平台密钥与数据保留期限。</p>
    </div>
    <button class="btn primary" @click="load(true)" :disabled="busy">
      <LoadingStatus v-if="busy && info && !mode" aria-label="正在校验" />
      <ShieldCheck v-else />
      {{ busy ? '检查中…' : '立即校验' }}
    </button>
  </div>
  <div v-if="error && !mode" class="notice danger">{{ error }}</div>
  <div v-if="busy && !info" aria-busy="true">
    <LoadingStatus class="empty">正在读取保护设置</LoadingStatus>
  </div>
  <div v-if="info" class="stack" :aria-busy="busy">
    <section class="card pad stack">
      <h2 class="row">
        <Vault />
        数据完整性
      </h2>
      <div class="checks">
        <div>
          <span>数据库与外键</span>
          <b>{{ info.check.at ? (info.check.database ? '正常' : '异常') : '等待检查' }}</b>
        </div>
        <div>
          <span>审计链与副本</span>
          <b>{{ info.check.at ? (info.check.audit ? '完整' : '异常') : '等待检查' }}</b>
        </div>
        <div>
          <span>目录与文件权限</span>
          <b>{{ info.private ? '已限制' : '需检查' }}</b>
        </div>
        <div>
          <span>在线审计 / 归档文件</span>
          <b>{{ info.online }} / {{ info.files }}</b>
        </div>
      </div>
      <div v-if="info.check.detail" class="notice danger">{{ info.check.detail }}</div>
      <p v-if="!info.private" class="notice warn">
        请检查数据目录、数据库和主密钥的访问权限。服务不会自动改写已有目录的权限。
      </p>
      <p class="small">
        每天检查一次，最近校验时间 {{ time(info.check.at) }}。审计副本位于数据目录的 audit
        文件夹，请单独备份。
      </p>
    </section>
    <section class="card">
      <div class="card-head wrap">
        <h2 class="row">
          <KeyRound />
          平台密钥
        </h2>
        <button class="btn" @click="open('rotation')">轮换内部密钥</button>
      </div>
      <p class="note small">
        站点接入凭据请在「站点管理」中轮换。已停用的备份、字段、审计密钥仍可用于读取或校验历史数据。
      </p>
      <KeyList :key="revision" />
    </section>
    <section v-if="retention" class="card pad stack">
      <h2 class="row">
        <Clock3 />
        保留期限
      </h2>
      <div class="form-grid">
        <label class="field">
          在线审计（天）
          <input type="number" min="7" max="3650" v-model.number="retention.online" />
        </label>
        <label class="field">
          审计副本（天）
          <input type="number" :min="retention.online" max="3650" v-model.number="retention.copies" />
        </label>
        <label class="field">
          月度验证日志（个月）
          <input type="number" min="0" max="120" v-model.number="retention.months" />
        </label>
      </div>
      <p class="small">
        在线审计从写入副本时起计算，副本保留期不得短于在线期限。月度日志包含当月，0
        表示不自动删除。在线验证事件保留天数在「备份与恢复」的计划中设置。
      </p>
      <div><button class="btn" @click="open('retention')">调整保留期限</button></div>
    </section>
    <section class="card pad stack">
      <h2 class="row">
        <FileDown />
        脱敏导出
      </h2>
      <p class="small">
        仅平台管理员可导出最近 10,000
        条结构化摘要。排除自由文本和设备信息，操作人使用匿名标识。下载操作记入审计。
      </p>
      <div class="tools">
        <button class="btn" @click="open('audit')">导出审计摘要</button>
        <button class="btn" @click="open('events')">导出验证日志</button>
      </div>
    </section>
  </div>
  <Modal
    ref="dialog"
    v-if="mode"
    :title="titles[mode]"
    :form-state="[purpose, revoke, starts, overlap, confirm, !!code]"
    :busy="busy"
    @close="open()"
  >
    <form class="stack" @submit.prevent="submit">
      <template v-if="mode === 'rotation'">
        <label class="field">
          密钥用途
          <AdminSelect v-model="purpose">
            <option v-for="(name, key) in names" :key="key" :value="key">{{ name }}</option>
          </AdminSelect>
        </label>
        <label class="check-line">
          <input type="checkbox" v-model="revoke" />
          紧急撤销全部旧版本，立即启用新版本
        </label>
        <template v-if="!revoke">
          <label class="field">
            生效时间（本地时间，留空立即生效）
            <input type="datetime-local" v-model="starts" />
          </label>
          <FormField v-if="['challenge', 'verify'].includes(purpose)" label="旧版本重叠期（分钟）">
            <input required type="number" min="0" max="1440" v-model.number="overlap" />
          </FormField>
        </template>
        <p class="notice warn">
          无重叠期时，旧版本的未完成挑战或待核销票据会失效。密钥轮换不更改库外主密钥。
        </p>
      </template>
      <template v-if="mode === 'retention'">
        <p class="notice warn">缩短期限后，后台将清理超期数据。请先保存所需副本。</p>
        <FormField label="输入 retention 以确认">
          <input v-model="confirm" required pattern="retention" autocomplete="off" />
        </FormField>
      </template>
      <p v-else-if="mode !== 'rotation'">导出文件为 JSON 格式，请仅保存至受控目录。</p>
      <OTP ref="otp" :disabled="busy" v-model="code" />
      <div v-if="error" class="notice danger">{{ error }}</div>
      <div class="form-actions">
        <button type="button" class="btn" :disabled="busy" @click="dialog?.requestDismiss()">取消</button>
        <button class="btn primary" :disabled="busy">确认{{ titles[mode] }}</button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.checks {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
  gap: 12px;
}
.checks div {
  display: grid;
  gap: 8px;
  padding: 16px;
  background: var(--canvas);
  border-radius: 10px;
}
.checks span {
  font-size: 13px;
  color: var(--gray);
}
.checks b {
  font-size: 19px;
}
.note {
  padding: 0 22px 16px;
  line-height: 1.7;
}
</style>
