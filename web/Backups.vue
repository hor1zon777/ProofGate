<script setup lang="ts">
import AdminSelect from './AdminSelect.vue'
import FormField from './FormField.vue'
import SectionTabs from './SectionTabs.vue'
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import {
  HardDrive,
  CalendarClock,
  ShieldCheck,
  Archive,
  Pin,
  PinOff,
  Upload,
  Download,
  Trash2,
  LoaderCircle,
  FileCheck2,
  FolderSync,
  CircleAlert,
  History,
  Info,
  LockKeyhole,
} from '@lucide/vue'
import { api, response, canBackup as can, time, size, errorText, notify, warn, APIError, app } from './app'
import LoadingStatus from './LoadingStatus.vue'
import Modal from './Modal.vue'
import OTP from './OTP.vue'
const dialog = ref<InstanceType<typeof Modal>>()

interface Plan {
  enabled: boolean
  zone: string
  hour: number
  every: number
  daily: number
  weekly: number
  since: number
  eventDays: number
  archiveLogs: boolean
}
interface Item {
  keyVersion: number
  id: string
  instance: string
  created: number
  kind: string
  note: string
  size: number
  verified: number
  broken: boolean
  replica: string
  imported: boolean
  pinned: boolean
  schema: number
}
interface Job {
  id: string
  action: string
  actor: string
  target: string
  started: number
  finished: number
  status: string
  detail: string
  stage?: string
}
interface Data {
  capacity: {
    limit: number
    reserve: number
    wal: number
    nearLimit: boolean
    lowSpace: boolean
    archiveError: boolean
    archivedAt: number
  }
  instance: string
  plan: Plan
  items: Item[]
  job: Job
  history: Job[]
  next: number
  last: number
  overdue: boolean
  free: number
  size: number
  replica: boolean
}
interface Preview {
  preview: string
  expires: number
  info: Item
  now: number
  instance: string
  changes: { id: string; name: string; state: string; before: number; after: number; review?: boolean }[]
}
const otp = ref<InstanceType<typeof OTP>>()
const titles: Record<string, string> = {
  manual: '立即备份',
  auto: '自动备份',
  safety: '恢复前备份',
  preview: '试恢复',
  restore: '正式恢复',
  delete: '删除备份',
  check: '完整性校验',
  export: '下载加密备份',
  import: '导入备份',
  pin: '调整保留状态',
  plan: '自动备份计划',
  replicate: '生成异机副本',
  prune: '过期清理',
  rollback: '恢复回滚',
}
const statuses: Record<string, string> = { success: '已完成', failed: '失败', running: '进行中' }
const kinds: Record<string, string> = { manual: '手动', auto: '自动', safety: '恢复前' }
const copies: Record<string, string> = { copied: '异机已保存', failed: '复制失败', local: '仅本机' }
const changes: Record<string, string> = {
  changed: '配置变化',
  unchanged: '配置相同',
  return_disabled: '恢复后停用',
  removed: '快照中不存在',
}
const data = ref<Data>(),
  plan = ref<Plan>(),
  current = ref<Item>(),
  preview = ref<Preview>()
const tab = ref('list'),
  mode = ref(''),
  note = ref(''),
  code = ref(''),
  confirm = ref(''),
  error = ref(''),
  problem = ref(''),
  pinning = ref('')
const upload = ref<File>(),
  loading = ref(true),
  working = ref(false),
  running = ref<Job>()
const latest = computed(() => data.value?.items.find((v) => v.verified && !v.broken))
const busy = computed(() => !!pinning.value || working.value || running.value?.status === 'running')
let timer = 0,
  alive = true,
  revision = 0,
  historyDirty = false
function schedule() {
  clearTimeout(timer)
  if (alive) timer = window.setTimeout(() => load(), running.value ? 1100 : 30000)
}
async function load() {
  if (pinning.value) return
  const request = ++revision
  loading.value = true
  if (!data.value) problem.value = ''
  try {
    if (running.value?.action === 'restore') {
      const session = await api<{ user: unknown; maintenance?: boolean }>('session')
      if (session.maintenance) return
      if (!session.user) {
        app.user = null
        app.sites = []
        app.selected = ''
        notify('恢复已完成，请重新登录')
        return
      }
    }
    const result = await api<Data>('backups')
    if (!alive || request !== revision) return
    data.value = result
    problem.value = ''
    historyDirty = false
    const j = result.job
    if (j.status === 'running') {
      running.value = j
    } else if (running.value) {
      running.value = undefined
      if (j.status === 'success') notify(titles[j.action] + '已完成')
    }
  } catch (e) {
    if (!alive || request !== revision) return
    if (e instanceof APIError && e.code === 'unavailable' && running.value?.action === 'restore') return
    if (e instanceof APIError && e.code === 'unauthorized') {
      notify('数据库已切换，请重新登录')
      return
    }
    problem.value = errorText(e)
  } finally {
    if (request === revision) {
      loading.value = false
      schedule()
    }
  }
}
async function togglePin(item: Item) {
  if (busy.value) return
  // Ignore any poll that started before this change.
  revision++
  loading.value = false
  clearTimeout(timer)
  pinning.value = item.id
  const pinned = !item.pinned
  try {
    await api('backups/' + item.id + '/pin', { pinned })
    if (!alive) return
    item.pinned = pinned
    historyDirty = true
    notify(pinned ? '已标记保留' : '已取消保留')
  } catch (e) {
    if (alive) warn(e)
  } finally {
    pinning.value = ''
    if (alive && historyDirty && tab.value === 'jobs') void load()
    else schedule()
  }
}
watch(tab, (next) => {
  if (next === 'jobs' && historyDirty) void load()
})
onMounted(load)
onBeforeUnmount(() => {
  alive = false
  clearTimeout(timer)
})
function open(next = '', item?: Item) {
  mode.value = next
  current.value = item
  confirm.value = note.value = code.value = error.value = ''
  if (next === 'plan' && data.value) plan.value = { ...data.value.plan }
  if (next !== 'restore') preview.value = undefined
  upload.value = undefined
}
function pick(e: Event) {
  upload.value = (e.target as HTMLInputElement).files?.[0]
}
async function submit() {
  if (working.value) return
  const id = current.value?.id
  const action = mode.value
  const endpoint = 'backups/' + id + '/' + action
  working.value = true
  error.value = ''
  let result = ''
  try {
    if (action === 'manual') {
      running.value = await api<Job>('backups', { note: note.value })
    } else if (action === 'plan') {
      await api('backups/plan', plan.value)
      result = '自动备份计划已更新'
    } else if (action === 'import') {
      if (!upload.value || upload.value.size > 64 * 2 ** 30) {
        error.value = '请选择有效的加密备份包，最大 64 GiB'
        return
      }
      await api('backups/import', upload.value)
      result = '已导入并校验备份'
    } else if (action === 'export') {
      const filename = 'proofgate-' + id + '.pcbk'
      const save = (
        window as Window & {
          showSaveFilePicker?: (o: { suggestedName: string }) => Promise<FileSystemFileHandle>
        }
      ).showSaveFilePicker
      if (save) {
        const handle = await save.call(window, { suggestedName: filename })
        const r = await response(endpoint, { code: code.value })
        if (!r.body) throw new Error('无法读取备份')
        await r.body.pipeTo(await handle.createWritable())
        result = '备份已保存到所选文件'
      } else {
        if ((current.value?.size || 0) > 512 * 2 ** 20) {
          error.value = '此浏览器不支持流式保存大文件，请使用桌面版 Chrome 或 Edge，或从服务器复制加密包。'
          return
        }
        const r = await response(endpoint, { code: code.value })
        const href = URL.createObjectURL(await r.blob()),
          link = document.createElement('a')
        link.href = href
        link.download = filename
        link.click()
        window.setTimeout(() => URL.revokeObjectURL(href), 60000)
        result = '已开始下载加密备份'
      }
    } else if (action === 'restore') {
      running.value = await api<Job>(endpoint, {
        code: code.value,
        preview: preview.value?.preview,
        expires: preview.value?.expires,
        confirm: confirm.value,
      })
    } else if (action === 'preview') {
      preview.value = await api<Preview>(endpoint, {})
      await load()
      return
    } else {
      await api(endpoint, { code: code.value, confirm: confirm.value })
      result = action === 'check' ? '备份完整性和外键检查均通过' : titles[action] + '已完成'
    }
    await otp.value?.showSuccess()
    await dialog.value?.close()
    if (result) notify(result)
    await load()
  } catch (e) {
    otp.value?.showError(e)
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = errorText(e)
  } finally {
    working.value = false
  }
}
function doNow(action: string, item: Item) {
  open(action, item)
  void submit()
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>备份与恢复</h1>
      <p>管理整个平台的 SQLite 加密快照和自动备份计划。</p>
    </div>
    <div class="tools">
      <button v-if="can('import')" class="btn" :disabled="busy" @click="open('import')">
        <Upload />
        导入备份
      </button>
      <button v-if="can('create')" class="btn primary" :disabled="busy" @click="open('manual')">
        <Archive />
        立即备份
      </button>
    </div>
  </div>
  <div class="stack" :aria-busy="loading || !!running">
    <div v-if="!data && loading" class="summary" aria-hidden="true">
      <section v-for="n in 3" :key="n" class="card pad skeleton">
        <h3>…</h3>
        <strong>…</strong>
        <p>…</p>
        <p v-if="n === 3">…</p>
      </section>
    </div>
    <div v-if="problem" class="notice danger">
      {{ problem }}
      <button class="link" @click="load">重试</button>
    </div>
    <div v-if="running" class="notice" role="status">
      <LoaderCircle class="spin" />
      {{ running.stage || titles[running.action] }}正在进行中。{{
        running.action === 'restore' ? '服务将进入维护模式，切换完成后需要重新登录。' : '完成后将自动更新。'
      }}
    </div>
    <template v-if="data">
      <div class="summary">
        <section class="card pad">
          <h3>
            <ShieldCheck />
            最近可用备份
          </h3>
          <strong>{{ latest ? time(latest.created) : '暂无备份' }}</strong>
          <p>
            {{
              latest
                ? size(latest.size) + ' · ' + (copies[latest.replica] || '待确认')
                : '创建第一份已校验的加密快照'
            }}
          </p>
        </section>
        <section class="card pad">
          <div class="spread">
            <h3>
              <CalendarClock />
              自动备份
            </h3>
            <button class="link" v-if="can('plan')" @click="open('plan')" :disabled="busy">编辑计划</button>
          </div>
          <strong>{{ data.plan.enabled ? '每 ' + data.plan.every + ' 小时' : '已关闭' }}</strong>
          <p>{{ data.next ? '下次执行 ' + time(data.next, true) + '（浏览器时间）' : '可在计划中启用' }}</p>
        </section>
        <section class="card pad">
          <h3>
            <HardDrive />
            存储空间
          </h3>
          <strong>
            {{ size(data.free) }}
            <small>可用</small>
          </strong>
          <p>
            主库 {{ size(data.size) }} · WAL {{ size(data.capacity.wal) }} · {{ data.items.length }} 份备份
          </p>
          <p>建议预留 {{ size(data.capacity.reserve) }} 备份空间</p>
        </section>
      </div>
      <div
        class="notice warn"
        v-if="data.capacity.nearLimit || data.capacity.lowSpace || data.capacity.archiveError"
      >
        <CircleAlert />
        <span>
          {{ data.capacity.lowSpace ? '备份工作空间不足，请释放磁盘空间。' : '' }}
          {{ data.capacity.nearLimit ? '主库已达到备份容量上限的 80%，请提前规划归档。' : '' }}
          {{ data.capacity.archiveError ? '日志归档或清理未完成，请检查磁盘与服务日志。' : '' }}
        </span>
      </div>
      <div
        v-if="data.overdue || data.job.status === 'failed' || latest?.replica === 'failed'"
        class="notice warn"
      >
        <CircleAlert />
        {{
          data.overdue
            ? '已超过自动备份计划时间，请检查磁盘和备份任务。'
            : latest?.replica === 'failed'
              ? '异机复制未成功，请检查挂载目录。'
              : data.job.detail || '最近任务执行失败'
        }}
      </div>
      <div class="spread wrap">
        <SectionTabs label="备份与任务" v-model="tab" :items="{ list: '备份历史', jobs: '任务记录' }" />
        <span class="mono muted">实例 {{ data.instance }}</span>
      </div>
      <div v-if="tab === 'list'" class="card">
        <div v-if="!data.items.length" class="empty">
          <Archive />
          <b>还没有备份</b>
          <p>手动创建快照，或等待下次计划执行。</p>
          <button v-if="can('create')" class="btn primary" @click="open('manual')" :disabled="busy">
            创建第一份备份
          </button>
        </div>
        <div v-else class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>快照时间 / 备注</th>
                <th>来源</th>
                <th>数据大小</th>
                <th>校验状态</th>
                <th>副本</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v in data.items" :key="v.id" :aria-busy="pinning === v.id">
                <td>
                  <b>{{ time(v.created) }}</b>
                  <Pin v-if="v.pinned" class="pin" />
                  <small class="note" :title="v.note">{{ v.note || v.id.slice(0, 12) }}</small>
                </td>
                <td>{{ v.imported ? '导入' : kinds[v.kind] || '未知' }}</td>
                <td>
                  {{ size(v.size) }}
                  <small v-if="v.keyVersion">密钥 v{{ v.keyVersion }}</small>
                </td>
                <td>
                  <span class="pill" :class="v.broken || !v.verified ? 'danger' : 'good'">
                    {{ v.broken || !v.verified ? '待检查' : '已校验' }}
                  </span>
                  <small v-if="v.verified">{{ time(v.verified, true) }}</small>
                </td>
                <td>{{ copies[v.replica] || '—' }}</td>
                <td>
                  <div class="tools ops">
                    <button class="link" :disabled="busy" @click="doNow('check', v)">校验</button>
                    <button
                      v-if="can('restore')"
                      class="link"
                      :disabled="busy || v.broken"
                      @click="doNow('preview', v)"
                    >
                      试恢复
                    </button>
                    <button
                      v-if="can('export')"
                      class="icon-btn flat"
                      title="下载"
                      aria-label="下载备份"
                      :disabled="busy || v.broken"
                      @click="open('export', v)"
                    >
                      <Download />
                    </button>
                    <button
                      v-if="can('plan')"
                      class="icon-btn flat"
                      :title="v.pinned ? '取消保留' : '标记保留'"
                      :aria-label="v.pinned ? '取消保留' : '标记保留'"
                      type="button"
                      :aria-disabled="busy"
                      @click="togglePin(v)"
                    >
                      <LoadingStatus v-if="pinning === v.id" aria-label="正在更新保留状态" />
                      <PinOff v-else-if="v.pinned" />
                      <Pin v-else />
                    </button>
                    <button
                      v-if="can('plan') && data.replica"
                      class="icon-btn flat"
                      title="重新复制"
                      aria-label="重新复制"
                      :disabled="busy"
                      @click="doNow('replicate', v)"
                    >
                      <FolderSync />
                    </button>
                    <button
                      v-if="can('delete')"
                      class="icon-btn flat"
                      title="删除本地备份"
                      aria-label="删除本地备份"
                      :disabled="busy || v.pinned"
                      @click="open('delete', v)"
                    >
                      <Trash2 />
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
      <section v-else class="card">
        <div class="card-head">
          <h2>最近 30 次任务</h2>
          <span class="small muted">独立于业务库保存</span>
        </div>
        <LoadingStatus v-if="loading && historyDirty" class="empty">正在更新任务记录</LoadingStatus>
        <div v-else-if="!data.history.length" class="empty">
          <History />
          暂无任务记录
        </div>
        <div v-else class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>任务</th>
                <th>开始时间</th>
                <th>操作人</th>
                <th>备份编号</th>
                <th>结果</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="j in data.history" :key="j.id">
                <td>{{ titles[j.action] }}</td>
                <td>{{ time(j.started) }}</td>
                <td>{{ j.actor }}</td>
                <td class="mono">{{ j.target || '—' }}</td>
                <td>
                  <span :class="['pill', j.status === 'success' ? 'good' : 'danger']">
                    {{ statuses[j.status] }}
                  </span>
                  <small>{{ j.detail }}</small>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
      <div class="notice">
        <LockKeyhole />
        <span>
          备份采用 AES-256-GCM 加密。请将
          <code>master.key</code>
          与备份分开保管，遗失后无法解密。{{
            data.replica
              ? '服务已配置外部副本目录。'
              : '当前只保留本机副本，可通过启动参数 -replica 指定已挂载的异机目录。'
          }}
        </span>
      </div>
    </template>
  </div>
  <Modal
    ref="dialog"
    v-if="mode"
    :title="titles[mode]"
    :busy="working"
    :form-state="[mode === 'plan' ? plan : null, note, confirm, !!upload, !!code]"
    :large="mode === 'preview' || mode === 'plan'"
    @close="open()"
  >
    <form @submit.prevent="submit" class="stack">
      <template v-if="mode === 'plan' && plan">
        <div class="spread">
          <b>启用自动备份</b>
          <button
            type="button"
            class="switch"
            aria-label="自动备份"
            role="switch"
            :aria-checked="plan.enabled"
            @click="plan.enabled = !plan.enabled"
          ></button>
        </div>
        <div class="form-grid">
          <FormField label="时区">
            <input v-model.trim="plan.zone" placeholder="Asia/Shanghai" required />
          </FormField>
          <label class="field">
            执行间隔
            <AdminSelect v-model.number="plan.every">
              <option v-for="n in [1, 6, 12, 24]" :value="n" :key="n">每 {{ n }} 小时</option>
            </AdminSelect>
          </label>
          <label class="field">
            基准时间
            <AdminSelect v-model.number="plan.hour">
              <option v-for="i in 24" :key="i" :value="i - 1">
                {{ String(i - 1).padStart(2, '0') }}:00
              </option>
            </AdminSelect>
          </label>
          <FormField label="最近自动备份保留数">
            <input v-model.number="plan.daily" type="number" min="1" max="60" required />
          </FormField>
          <FormField label="额外保留的周备份数">
            <input v-model.number="plan.weekly" type="number" min="0" max="52" required />
          </FormField>
        </div>
        <FormField label="在线验证日志保留天数（7 到 30）">
          <input type="number" v-model.number="plan.eventDays" min="7" max="30" required />
          <small>缩短后将在下次清理时移除超期事件。业务反馈仍保留 30 天。</small>
        </FormField>
        <label class="check-line">
          <input type="checkbox" v-model="plan.archiveLogs" />
          清理前按 UTC 月份归档到本机 logs 目录
        </label>
        <p v-if="plan.archiveLogs" class="notice warn">
          归档为独立 SQLite
          文件，需单独保护和备份。平台管理员可在「密钥与数据保护」设置清理期限。月度日志不随主库恢复。
        </p>
        <p class="notice">
          以基准时间为锚点按设定间隔重复。重启会补做一次错过的备份。自动清理仅影响未锁定的本机自动备份。
        </p>
      </template>
      <template v-else-if="mode === 'manual'">
        <p>创建所有站点、策略、账户及验证记录的加密快照。备份期间可继续提供验证服务。</p>
        <label class="field">
          备注（选填）
          <input v-model.trim="note" maxlength="100" placeholder="例如 调整风控策略前" />
        </label>
      </template>
      <template v-else-if="mode === 'import'">
        <p class="notice">
          <Info />
          仅接受当前实例生成的加密包。导入时会先解密校验，不会切换数据库。
        </p>
        <FormField label="选择 .pcbk 文件（最大 64 GiB）">
          <input type="file" accept=".pcbk" required @change="pick" />
        </FormField>
      </template>
      <template v-else-if="mode === 'preview' && preview">
        <div class="notice good">
          <FileCheck2 />
          试恢复成功。备份已解密，数据库完整性和外键检查均通过。在线数据未改变。
        </div>
        <dl class="details">
          <dt>来源实例</dt>
          <dd>{{ preview.instance }}</dd>
          <dt>快照时间</dt>
          <dd>{{ time(preview.info.created) }}</dd>
          <dt>结构版本</dt>
          <dd>v{{ preview.info.schema }}</dd>
          <dt>备份密钥版本</dt>
          <dd>v{{ preview.info.keyVersion }}</dd>
          <dt>可能丢失的数据</dt>
          <dd>从 {{ time(preview.info.created) }} 至切换时的变更</dd>
        </dl>
        <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>受影响站点</th>
                <th>版本变化</th>
                <th>状态</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="change in preview.changes" :key="change.id">
                <td>{{ change.name }}</td>
                <td>v{{ change.before }} → v{{ change.after }}</td>
                <td>
                  {{ changes[change.state] }}
                  <small v-if="change.review">需重新确认启用</small>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="small">
          正式恢复保留现有成员权限、密钥撤销记录、配额和封禁。策略或来源变化的站点会停用，需管理员复核。
        </p>
      </template>
      <template v-else-if="['export', 'delete', 'restore'].includes(mode) && current">
        <div class="info-block">
          备份编号
          <code>{{ current.id }}</code>
          <br />
          {{ time(current.created) }} · {{ current.note || kinds[current.kind] }}
        </div>
        <template v-if="mode === 'restore' || mode === 'delete'">
          <div v-if="mode === 'restore'" class="notice danger">
            <CircleAlert />
            将以该快照替换实例
            {{ data?.instance }}
            的所有站点数据。恢复前自动创建保护备份。切换期间暂停服务，所有未完成的验证和登录会话将失效。
          </div>
          <FormField label="输入完整备份编号以确认">
            <input v-model.trim="confirm" autocomplete="off" required />
          </FormField>
        </template>
        <p v-if="mode === 'delete'" class="notice warn">
          将永久删除这份本地备份。最后一份可用备份受到保护，异机副本不受影响。
        </p>
        <OTP ref="otp" :disabled="working" v-model="code" />
      </template>
      <p v-if="working" class="muted">正在执行{{ titles[mode] }}，请稍候</p>
      <div class="notice danger" v-if="error">{{ error }}</div>
      <div v-if="!working" class="form-actions">
        <button type="button" class="btn" @click="dialog?.requestDismiss()">
          {{ error || mode === 'preview' ? '关闭' : '取消' }}
        </button>
        <button
          v-if="mode === 'preview' && preview"
          type="button"
          class="btn destructive"
          @click.prevent="open('restore', current)"
        >
          继续正式恢复
        </button>
        <button
          v-else-if="['plan', 'manual', 'import', 'export', 'delete', 'restore'].includes(mode)"
          class="btn"
          :class="mode === 'delete' || mode === 'restore' ? 'destructive' : 'primary'"
          :disabled="['restore', 'delete'].includes(mode) && confirm !== current?.id"
        >
          {{ mode === 'plan' ? '保存计划' : mode === 'manual' ? '开始备份' : '确认' + titles[mode] }}
        </button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
}
.summary h3 {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 500;
  color: var(--dim);
}
.summary h3 svg {
  color: var(--brand);
}
.summary strong {
  display: block;
  font-size: 21px;
  margin: 14px 0 3px;
  letter-spacing: -0.03em;
}
.summary p {
  font-size: 12px;
}
.pin {
  color: var(--primary);
  width: 14px;
  height: 14px;
  margin-left: 6px;
}
.note {
  max-width: 200px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ops {
  flex-wrap: nowrap;
  gap: 7px;
}
.ops .link {
  margin-right: 5px;
}
.ops .icon-btn {
  width: 26px;
  height: 28px;
  min-height: 28px;
}
@media (max-width: 1160px) {
  .summary .pad {
    padding: 16px;
  }
  .summary strong {
    font-size: 18px;
  }
}
@media (max-width: 785px) {
  .summary {
    grid-template-columns: 1fr;
    gap: 10px;
  }
  .summary strong {
    margin: 6px 0 1px;
  }
}
</style>
