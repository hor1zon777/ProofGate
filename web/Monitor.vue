<script setup lang="ts">
import KpiSkeleton from './KpiSkeleton.vue'
import AdminSelect from './AdminSelect.vue'
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import {
  Pause,
  Play,
  Clock3,
  Send,
  BadgeCheck,
  ShieldAlert,
  Cpu,
  Database,
  HardDrive,
  MemoryStick,
  Activity,
  ArrowRight,
} from '@lucide/vue'
import { app, api, owner, errorText, size, time } from './app'
import Trend, { type Point } from './Trend.vue'
type Totals = {
  hits: number
  success: number
  denied: number
  failures: number
  busy: number
  peak: number
}
type Sample = {
  at: number
  cpu: number | null
  heap: number
  routines: number
  free: number
  db: number
  wal: number
  waits: number
}
type Result = {
  at: number
  points: Point[]
  samples?: Sample[]
  requests?: Totals
  latency?: Record<string, number>
  monitorError?: string
}
const data = ref<Result>(),
  paused = ref(false),
  error = ref('')
let tick = 0,
  seq = 0
const loading = ref(true)
async function load() {
  loading.value = true
  if (!data.value) error.value = ''
  const n = ++seq
  try {
    const body = await api<Result>('monitor?site=' + app.selected)
    if (n === seq) {
      data.value = body
      error.value = ''
    }
  } catch (e) {
    if (n === seq) error.value = errorText(e)
  } finally {
    if (n === seq) loading.value = false
  }
}
watch(() => app.selected, load)
watch(paused, (v) => {
  if (!v) void load()
})
onMounted(() => {
  void load()
  tick = window.setInterval(() => {
    if (!paused.value && !document.hidden) void load()
  }, 3000)
})
onBeforeUnmount(() => {
  seq++
  clearInterval(tick)
})
const current = computed(() => data.value?.samples?.at(-1))
const cards = computed(() => {
  const pts = data.value?.points || []
  const sum = (k: keyof Point) => pts.reduce((t, v) => t + v[k], 0)
  const peak = Math.max(0, ...pts.map((p) => p.issued))
  return [
    {
      name: '每秒签发',
      value: (sum('issued') / 60).toFixed(2),
      note: '峰值 ' + peak + ' 次/秒',
      icon: Activity,
    },
    { name: '挑战签发', value: sum('issued'), note: '完成计算 ' + sum('solved') + ' 次', icon: Send },
    { name: '复验通过', value: sum('verified'), note: '已成功核销的票据', icon: BadgeCheck },
    { name: '拒绝事件', value: sum('denied'), note: '风控与票据拒绝', icon: ShieldAlert },
  ]
})
const resources = computed(() => {
  const last = current.value
  if (!last) return []
  const defs = [
    {
      key: 'cpu',
      title: '进程 CPU',
      icon: Cpu,
      label: last.cpu == null ? '采样中' : last.cpu.toFixed(2) + '%',
      sub: '占主机逻辑核心总量',
    },
    {
      key: 'heap',
      title: 'Go 堆内存',
      icon: MemoryStick,
      label: size(last.heap),
      sub: '协程 ' + last.routines + ' 个',
    },
    { key: 'db', title: '主数据库', icon: Database, label: size(last.db), sub: 'WAL ' + size(last.wal) },
    { key: 'free', title: '磁盘可用', icon: HardDrive, label: size(last.free), sub: '当前数据目录所在卷' },
  ] as const
  return defs.map((d) => {
    const nums = (data.value?.samples || []).map((x) => x[d.key]).filter((x): x is number => x !== null)
    const min = Math.min(...nums),
      max = Math.max(...nums)
    const path = nums
      .map(
        (y, i) =>
          (i ? 'L' : 'M') +
          (i * 160) / Math.max(1, nums.length - 1) +
          ',' +
          (max === min ? 24 : 43 - (39 * (y - min)) / (max - min)),
      )
      .join(' ')
    return { ...d, path: nums.length > 1 ? path : 'M0,24 L160,24' }
  })
})
</script>
<template>
  <div class="page-head">
    <div>
      <h1>实时监控</h1>
      <p>
        最近 60 秒 · {{ paused ? '刷新已暂停' : '每 3 秒更新' }}
        <span v-if="data">· {{ time(data.at).slice(-8) }}</span>
      </p>
    </div>
    <div class="tools">
      <AdminSelect v-model="app.selected" aria-label="流量范围">
        <option value="" v-if="owner">全部站点</option>
        <option v-for="s in app.sites" :value="s.id" :key="s.id">{{ s.name }}</option>
      </AdminSelect>
      <button class="btn" @click="paused = !paused">
        <Play v-if="paused" />
        <Pause v-else />
        {{ paused ? '继续刷新' : '暂停刷新' }}
      </button>
    </div>
  </div>
  <div class="stack" :aria-busy="loading">
    <div class="notice danger" v-if="error || data?.monitorError">{{ error || data?.monitorError }}</div>
    <KpiSkeleton v-if="!data && loading" />
    <template v-if="data">
      <div class="card kpis">
        <div class="kpi" v-for="card in cards" :key="card.name">
          <span>
            <component :is="card.icon" />
            {{ card.name }}
          </span>
          <strong>{{ card.value }}</strong>
          <small>{{ card.note }}</small>
        </div>
      </div>
      <Trend :points="data.points" :hours="0" />
      <template v-if="owner && data.requests">
        <div class="spread wrap">
          <div>
            <h2>全站服务状态</h2>
            <p class="small">进程和存储每 10 秒采样，保留最近 60 个采样点。各曲线按自身范围缩放。</p>
          </div>
          <a class="link" href="#alerts">
            告警中心
            <ArrowRight />
          </a>
        </div>
        <div class="card kpis">
          <div class="kpi" v-for="d in resources" :key="d.key">
            <span>
              <component :is="d.icon" />
              {{ d.title }}
            </span>
            <strong>{{ d.label }}</strong>
            <small>{{ d.sub }}</small>
            <svg viewBox="0 0 160 48" class="trace" preserveAspectRatio="none" aria-hidden="true">
              <path :d="d.path + ' L160 48 L0 48 Z'" fill="var(--active)" />
              <path
                :d="d.path"
                fill="none"
                stroke="var(--ring)"
                stroke-width="1.6"
                vector-effect="non-scaling-stroke"
              />
            </svg>
          </div>
        </div>
        <div class="panes">
          <div class="card pad stack">
            <h2>近一分钟接口请求</h2>
            <div class="spread">
              <span class="muted">请求总量</span>
              <b>{{ data.requests.hits }} 次</b>
            </div>
            <div class="distribution" v-if="data.requests.hits">
              <span
                v-for="k in ['success', 'denied', 'failures'] as const"
                :key="k"
                :class="k"
                :style="{ width: (100 * data.requests[k]) / data.requests.hits + '%' }"
              ></span>
            </div>
            <div class="spread wrap labels">
              <span>2xx　{{ data.requests.success }}</span>
              <span>4xx　{{ data.requests.denied }}</span>
              <span>5xx　{{ data.requests.failures }}</span>
            </div>
            <p class="small">每秒峰值 {{ data.requests.peak }} · 数据库忙 {{ data.requests.busy }} 次</p>
          </div>
          <div class="card pad stack">
            <h2 class="row">
              <Clock3 />
              服务端耗时 P95
            </h2>
            <div
              v-for="(label, k) in { issue: '挑战签发', solve: '答案验证', verify: '票据核销' }"
              :key="k"
              class="spread"
            >
              <span class="muted">{{ label }}</span>
              <b>{{ data.latency?.[k] == null ? '—' : data.latency[k].toFixed(2) + ' ms' }}</b>
            </div>
            <p class="small">每类接口近 10 分钟最新 1,024 个样本</p>
          </div>
        </div>
      </template>
    </template>
  </div>
</template>
<style scoped>
.trace {
  width: 100%;
  height: 42px;
}
.panes {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 18px;
}
.panes .card {
  gap: 12px;
  font-size: 13px;
}
.distribution {
  display: flex;
  border-radius: 5px;
  background: var(--canvas);
  height: 10px;
  overflow: hidden;
}
.success {
  background: #14b8a6;
}
.denied {
  background: #f59e0b;
}
.failures {
  background: #f43f5e;
}
.labels {
  font-size: 13px;
}
.labels span:first-child {
  color: var(--green);
}
.labels span:nth-child(2) {
  color: var(--amber);
}
.labels span:last-child {
  color: var(--bad);
}
@media (max-width: 700px) {
  .panes {
    grid-template-columns: 1fr;
  }
}
</style>
