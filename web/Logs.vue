<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import { computed, onMounted, ref, watch } from 'vue'
import { ScrollText, ChevronLeft, ChevronRight } from '@lucide/vue'
import { api, app, stages, siteLabel, time, owner, errorText, type Entry } from './app'
import EventTable from './EventTable.vue'
import Modal from './Modal.vue'
const props = defineProps<{ audit: boolean }>()
interface AuditEntry {
  id: number
  at: number
  actor: string
  site: string
  action: string
  detail: string
}
const labels: Record<string, string> = {
  'decision.review': '风控复核',
  'site.updated': '更新站点配置',
  'site.created': '创建站点',
  'alert.ack': '确认告警',
  'alert.policy': '调整告警阈值',
  'site.brand': '更新组件外观',
  'account.profile': '更新个人资料',
  'account.activated': '完成账户设置',
  'account.invite': '邀请成员',
  'account.status': '更改账号状态',
  'account.cancel': '撤回邀请',
  'key.rotated': '轮换密钥',
  'key.revoked': '撤销密钥',
  'recovery.offline': '离线恢复',
  'protection.export': '导出脱敏数据',
  'protection.retention': '修改数据保留期',
  'cost.adjust': '业务费用冲正',
  'policy.auto_rollback': '策略自动回滚',
  'ban.add': '添加封禁',
  'ban.removed': '解除封禁',
  'password.changed': '修改密码',
  'device.trust': '信任设备',
  'security.forget': '取消设备信任',
  'security.cdn': '修改 CDN 与真实 IP 设置',
  'login.success': '登录成功',
  'login.denied': '登录被拒',
  'owner.recovery': '管理员恢复',
  'backup.manual': '手动备份',
  'backup.schedule': '调整备份计划',
  'update.schedule': '调整自动更新计划',
  'update.proxy': '调整 GitHub 加速代理',
  'update.check': '检查正式版本',
  'update.upgrade': '确认手动升级',
  'update.rollback': '确认版本回滚',
  'update.start': '执行手动更新任务',
  'update.release': '获取正式版本信息',
  'update.result': '自动更新结果',
  'backup.auto': '自动备份',
  'backup.delete': '删除备份',
  'backup.pin': '调整保留状态',
  'backup.import': '导入备份',
  'backup.export': '导出备份',
  'backup.check': '校验备份',
  'backup.restore': '正式恢复',
  'backup.preview': '试恢复',
  'backup.replicate': '复制备份',
}
const hours = ref(24),
  stage = ref(''),
  action = ref(''),
  cursors = ref<number[]>([]),
  error = ref(''),
  loading = ref(false)
const actions = computed(() =>
  Array.from(
    new Set(app.sites.filter((s) => !app.selected || s.id === app.selected).flatMap((s) => s.actions)),
  ),
)
const events = ref<Entry[]>([]),
  records = ref<AuditEntry[]>([]),
  detail = ref<AuditEntry>()
const count = computed(() => (props.audit ? records.value.length : events.value.length))
let seq = 0
async function load() {
  const n = ++seq
  const q = new URLSearchParams({
    site: app.selected,
    hours: String(hours.value),
    stage: stage.value,
    action: action.value,
    before: String(cursors.value.at(-1) || ''),
  })
  loading.value = true
  error.value = ''
  try {
    if (props.audit) {
      const rows = await api<AuditEntry[]>('audit?' + q)
      if (seq === n) records.value = rows
    } else {
      const rows = await api<Entry[]>('events?' + q)
      if (seq === n) events.value = rows
    }
  } catch (e) {
    if (seq === n) error.value = errorText(e)
  } finally {
    if (seq === n) loading.value = false
  }
}
const currentPage = computed(() => cursors.value.length + 1)
// The API returns cursors, not a total. Only offer direct jumps to known pages.
const previousPages = computed(() => {
  const n = currentPage.value
  return n > 4 ? [1, null, n - 2, n - 1] : Array.from({ length: n - 1 }, (_, i) => i + 1)
})
function page(target: number) {
  if (target > currentPage.value) {
    const last = (props.audit ? records.value : events.value).at(-1)
    if (!last) return
    cursors.value.push(last.id)
  } else cursors.value.length = target - 1
  void load()
}
watch(
  () => app.selected,
  () => (action.value = ''),
)
watch([hours, stage, action, () => app.selected], () => {
  cursors.value = []
  void load()
})
onMounted(load)
function resetFilters() {
  hours.value = 24
  stage.value = action.value = ''
  app.selected = app.user?.site || ''
  cursors.value = []
  void load()
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>{{ audit ? '操作审计' : '验证日志' }}</h1>
      <p>
        {{
          audit
            ? '追踪管理账户登录、配置变更与敏感操作。'
            : '查看在线保留期内的签发、计算、复验和业务反馈事件。'
        }}
      </p>
    </div>
  </div>
  <section class="card" :aria-busy="loading">
    <div class="card-head">
      <div class="tools">
        <AdminSelect v-model="app.selected" aria-label="筛选站点">
          <option v-if="owner" value="">全部站点</option>
          <option v-for="s in app.sites" :key="s.id" :value="s.id">{{ s.name }}</option>
        </AdminSelect>
        <template v-if="!audit">
          <AdminSelect v-model="action" aria-label="筛选动作">
            <option value="">全部动作</option>
            <option v-for="a in actions" :key="a">{{ a }}</option>
          </AdminSelect>
          <AdminSelect v-model="stage" aria-label="筛选阶段">
            <option value="">全部阶段</option>
            <option v-for="(v, k) in stages" :value="k" :key="k">{{ v }}</option>
          </AdminSelect>
          <AdminSelect v-model.number="hours" aria-label="时间范围">
            <option :value="24">最近 24 小时</option>
            <option :value="168">最近 7 天</option>
            <option :value="720">最近 30 天</option>
          </AdminSelect>
        </template>
      </div>
      <button class="link" @click="resetFilters">重置</button>
    </div>
    <div v-if="error" class="notice danger">
      {{ error }}
      <button class="link" @click="load">重试</button>
    </div>
    <LoadingStatus v-else-if="loading" class="empty" />
    <EventTable v-else-if="!audit" :rows="events" />
    <div class="empty" v-else-if="!records.length">
      <ScrollText />
      没有匹配的审计记录
    </div>
    <div class="table-wrap" v-else>
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>操作人</th>
            <th>范围</th>
            <th>操作</th>
            <th>详情</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="v in records" :key="v.id">
            <td>{{ time(v.at) }}</td>
            <td>{{ v.actor }}</td>
            <td>{{ siteLabel(v.site) }}</td>
            <td>
              <span :class="{ danger: v.action === 'login.denied' }">
                {{ labels[v.action] || v.action }}
              </span>
            </td>
            <td><button class="link" @click="detail = v">查看详情</button></td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="table-pages">
      <span>本页 {{ count }} 项</span>
      <div class="pagination" role="group" aria-label="分页">
        <button
          aria-label="上一页"
          title="上一页"
          @click="page(currentPage - 1)"
          :disabled="!cursors.length || loading"
        >
          <ChevronLeft />
        </button>
        <template v-for="n in previousPages" :key="n ?? 'gap'">
          <span v-if="n === null" aria-hidden="true">…</span>
          <button v-else :aria-label="'第 ' + n + ' 页'" :disabled="loading" @click="page(n)">
            {{ n }}
          </button>
        </template>
        <span aria-current="page" :aria-label="'第 ' + currentPage + ' 页'">{{ currentPage }}</span>
        <button
          aria-label="下一页"
          title="下一页"
          :disabled="count < 50 || loading"
          @click="page(currentPage + 1)"
        >
          <ChevronRight />
        </button>
      </div>
    </div>
  </section>
  <Modal v-if="detail" large title="审计详情" @close="detail = undefined">
    <dl class="details">
      <dt>操作人</dt>
      <dd>{{ detail.actor }}</dd>
      <dt>操作时间</dt>
      <dd>{{ time(detail.at) }}</dd>
      <dt>事件类型</dt>
      <dd>{{ detail.action }}</dd>
      <dt>内容</dt>
      <dd>
        <pre class="info-block">{{
          detail.detail === 'null' ? '—' : JSON.stringify(JSON.parse(detail.detail), null, 2)
        }}</pre>
      </dd>
    </dl>
  </Modal>
</template>
