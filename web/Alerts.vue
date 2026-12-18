<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import FormField from './FormField.vue'
import SectionTabs from './SectionTabs.vue'
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { BellRing, ShieldCheck, Settings2, Clock3, Check, Info } from '@lucide/vue'
import { api, app, time, errorText, notify } from './app'
import Modal from './Modal.vue'
const dialog = ref<InstanceType<typeof Modal>>()

type Incident = {
  id: string
  kind: string
  summary: string
  level: 'warn' | 'critical'
  opened: number
  ack: number
  actor: string
  closed: number
}
const labels = {
  peak: '每秒请求峰值',
  denyPercent: '4xx 比例（%）',
  minSamples: '比例告警最少请求数',
  failures: '每分钟服务错误数',
  latency: '接口 P95（毫秒）',
  cpu: '进程 CPU（%）',
  heap: 'Go 堆内存（MiB）',
  free: '可用磁盘下限（MiB）',
  wal: 'WAL 大小（MiB）',
}
type Limits = Record<keyof typeof labels, number>
const names: Record<string, string> = {
  traffic: '流量峰值',
  denied: '客户端错误比例',
  errors: '服务错误',
  busy: '数据库忙',
  latency: '接口耗时',
  cpu: '进程 CPU',
  heap: '堆内存',
  wal: 'WAL 容量',
  disk: '磁盘余量',
  capacity: '备份容量',
  overdue: '备份逾期',
  cleanup: '归档与清理',
  backup: '备份任务',
  replica: '异机复制',
}
const data = ref<{ config: Limits; defaults: Limits; count: number; items: Incident[] }>(),
  form = ref<Limits>(),
  error = ref(''),
  pending = ref(false),
  tab = ref('active')
const rows = computed(
  () => data.value?.items.filter((v) => (tab.value === 'active' ? !v.closed : !!v.closed)) || [],
)
const count = computed(() => data.value?.items.filter((v) => !v.closed).length || 0)
let timer = 0,
  seq = 0
const loading = ref(true)
async function load() {
  loading.value = true
  if (!data.value) error.value = ''
  const n = ++seq
  try {
    const result = await api<NonNullable<typeof data.value>>('alerts')
    if (seq !== n) return
    data.value = result
    app.alertCount = result.count
    error.value = ''
  } catch (e) {
    if (n === seq) error.value = errorText(e)
  } finally {
    if (n === seq) loading.value = false
  }
}
async function ack(row: Incident) {
  pending.value = true
  try {
    await api('alerts/' + row.id + '/ack', {})
    await load()
    notify('已确认告警，持续监控恢复情况')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    pending.value = false
  }
}
async function save() {
  pending.value = true
  error.value = ''
  try {
    await api('alerts/config', form.value)
    await dialog.value?.close()
    await load()
    notify('已保存告警阈值')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    pending.value = false
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!document.hidden && !form.value && !pending.value) void load()
  }, 10000)
})
onBeforeUnmount(() => {
  seq++
  clearInterval(timer)
})
</script>
<template>
  <div class="page-head">
    <div>
      <h1>告警中心</h1>
      <p>全站运行告警 · 每 10 秒检查 · 仅在控制台内通知</p>
    </div>
    <button class="btn" v-if="data" @click="form = { ...data.config }">
      <Settings2 />
      告警阈值
    </button>
  </div>
  <div class="stack" :aria-busy="loading || pending">
    <div class="notice danger" v-if="error && !form">
      {{ error }}
      <button class="link" @click="load">重试</button>
    </div>
    <LoadingStatus class="empty" v-if="!data && loading">正在读取告警</LoadingStatus>
    <template v-if="data">
      <div class="card banner row" :class="{ warn: data.count > 0 }">
        <span class="icon">
          <BellRing v-if="count > 0" />
          <ShieldCheck v-else />
        </span>
        <div>
          <h2>
            {{
              data.count
                ? data.count + ' 条告警待确认'
                : count
                  ? '所有活动告警均已确认'
                  : '当前没有活动告警'
            }}
          </h2>
          <p>
            {{
              count
                ? '确认只记录处理人，监控值恢复后自动结束告警。'
                : '当验证接口、系统资源或备份状态出现异常时，告警会显示在这里。'
            }}
          </p>
        </div>
      </div>
      <div class="spread wrap">
        <SectionTabs
          label="告警状态"
          v-model="tab"
          :items="{ active: '活动告警（' + count + '）', past: '恢复记录' }"
        />
        <a class="link" href="#monitor">查看实时监控</a>
      </div>
      <section class="card">
        <div class="empty" v-if="!rows.length">
          <Clock3 />
          {{ tab === 'active' ? '没有待处理或持续中的告警' : '暂无已恢复的告警' }}
        </div>
        <div v-for="item in rows" :key="item.id" class="incident spread wrap">
          <div class="description">
            <div class="tools">
              <b>{{ names[item.kind] || item.kind }}</b>
              <span
                class="pill"
                :class="item.closed ? 'good' : item.level === 'critical' ? 'danger' : 'warn'"
              >
                {{ item.closed ? '已恢复' : item.level === 'critical' ? '严重' : '提醒' }}
              </span>
              <span class="pill" v-if="item.ack">已确认</span>
            </div>
            <p>{{ item.summary }}</p>
            <div class="tools small muted">
              <span>触发 {{ time(item.opened) }}</span>
              <span v-if="item.ack">{{ item.actor }} 确认于 {{ time(item.ack) }}</span>
              <span v-if="item.closed">恢复 {{ time(item.closed) }}</span>
            </div>
          </div>
          <button class="btn" v-if="!item.closed && !item.ack" @click="ack(item)" :disabled="pending">
            <Check />
            确认告警
          </button>
        </div>
      </section>
      <div class="notice">
        <Info />
        同类异常持续期间只创建一条记录，摘要保留首次触发值。展示最近 200 条，已恢复记录保留 90
        天。服务停止时，内置监控也会停止。
      </div>
    </template>
  </div>
  <Modal
    ref="dialog"
    v-if="form && data"
    title="告警阈值"
    :form-state="form"
    large
    :busy="pending"
    @close="form = undefined"
  >
    <form class="stack" @submit.prevent="save">
      <p class="small">
        流量和错误按近 60 秒累计，耗时按近 10 分钟每类接口最后 1,024
        个样本计算。磁盘低于或等于下限时提醒，其余指标达到阈值时提醒。
      </p>
      <div class="form-grid">
        <FormField v-for="(label, k) of labels" :key="k" :label="label">
          <input
            type="number"
            v-model.number="form[k]"
            min="1"
            :max="k === 'cpu' || k === 'denyPercent' ? 100 : 10000000"
            required
            :aria-label="label"
          />
        </FormField>
      </div>
      <div class="notice danger" v-if="error">{{ error }}</div>
      <div class="spread wrap">
        <button class="link" type="button" @click="form = { ...data.defaults }">恢复默认值</button>
        <div class="tools">
          <button type="button" class="btn" @click="dialog?.requestDismiss()">取消</button>
          <button class="btn primary" :disabled="pending">保存阈值</button>
        </div>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.banner {
  padding: 24px;
  gap: 17px;
}
.banner p {
  font-size: 13px;
  margin-top: 5px;
}
.icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 14px;
  background: var(--good-bg);
  color: var(--green);
  flex: none;
}
.icon svg {
  width: 23px;
  height: 23px;
}
.warn .icon {
  background: var(--warn-bg);
  color: var(--amber);
}
.incident {
  padding: 21px 23px;
}
.incident + .incident {
  border-top: 1px solid var(--line);
}
.description {
  display: grid;
  gap: 6px;
}
.description p {
  color: var(--dim);
  font-size: 13px;
}
</style>
