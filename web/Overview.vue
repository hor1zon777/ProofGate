<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import {
  ChevronRight,
  ListFilter,
  HardDrive,
  ArrowRight,
  Send,
  Timer,
  ShieldAlert,
  BadgeCheck,
  LoaderCircle,
  ChartNoAxesColumn,
  ExternalLink,
} from '@lucide/vue'
import { api, app, owner, stages, time, size, reasons, errorText, type Entry } from './app'
import Trend, { type Point } from './Trend.vue'
import EventTable from './EventTable.vue'

type Health = {
  p95: Record<string, number>
  failures: number
  busy: number
  requests: number
  wal: number
  writeWaits: number
}
type Result = {
  health?: Health
  points: Point[]
  counts: Record<string, number>
  denials: Record<string, number>
  rules: Record<string, number>
  timings: Record<string, { p95: number; p50: number; n: number } | null>
  to: number
}
const hours = ref(24),
  advanced = ref(false),
  action = ref(''),
  version = ref('')
const data = ref<Result>(),
  rows = ref<Entry[]>([]),
  error = ref('')
const backup = ref<{ at: number; state: string; caution: boolean }>()
const actions = computed(() =>
  Array.from(
    new Set(app.sites.filter((s) => !app.selected || s.id === app.selected).flatMap((s) => s.actions)),
  ),
)
const fmt = (n: number) => n.toLocaleString('zh-CN')
const percent = (n: number, d: number) => (d ? +((100 * n) / d).toFixed(1) + '%' : '—')
const counts = computed(() => data.value?.counts || {})
const cards = computed(() => {
  const c = counts.value,
    t = data.value?.timings.all
  return [
    {
      name: '挑战签发量',
      value: fmt(c.issued || 0),
      desc: '完成 PoW  ' + fmt(c.solved || 0) + ' 次',
      icon: Send,
      color: 'blue',
    },
    {
      name: '复验通过率',
      value: percent(c.verified, c.issued),
      desc: '复验通过  ' + fmt(c.verified || 0) + ' 次',
      icon: BadgeCheck,
      color: 'mint',
    },
    {
      name: '拒绝请求',
      value: fmt(c.denied || 0),
      desc: '含未通过的票据核销请求',
      icon: ShieldAlert,
      color: 'orange',
    },
    {
      name: '计算耗时 P95',
      value: t ? fmt(t.p95) : '—',
      unit: t ? 'ms' : '',
      desc: t ? '中位数  ' + fmt(t.p50) + ' ms' : '等待客户端上报',
      icon: Timer,
      color: 'purple',
    },
  ]
})
const funnel = ['issued', 'solved', 'verified', 'completed']
const rules = computed(() => {
  const pairs = Object.entries({ ...data.value?.rules, ...data.value?.denials })
  return pairs.sort((a, b) => b[1] - a[1]).slice(0, 6)
})
let request = 0,
  interval = 0
async function load() {
  const seq = ++request
  const q = new URLSearchParams({
    hours: hours.value.toString(),
    site: app.selected,
    action: action.value,
    version: version.value,
  }).toString()
  try {
    const [stats, recent] = await Promise.all([
      api<Result>('dashboard?' + q),
      api<Entry[]>('events?recent=1&' + q),
    ])
    if (seq !== request) return
    data.value = stats
    rows.value = recent
    error.value = ''
    if (owner.value) {
      const result = await api<{
        items: { verified: number; broken: boolean; created: number; replica: string }[]
        overdue: boolean
        job: { status: string }
        next: number
      }>('backups')
      const item = result.items.find((v) => v.verified && !v.broken)
      const state =
        item?.replica === 'copied'
          ? '已生成异机副本'
          : item?.replica === 'failed'
            ? '异机复制失败'
            : '仅本机'
      if (seq === request)
        backup.value = {
          at: item?.created || 0,
          state: result.overdue
            ? '已错过备份计划'
            : result.job.status === 'failed'
              ? '最近任务失败'
              : item
                ? state
                : result.next
                  ? '下次 ' + time(result.next, true)
                  : '自动备份已关闭',
          caution: result.overdue || result.job.status === 'failed' || item?.replica === 'failed',
        }
    }
  } catch (e) {
    if (seq === request) error.value = errorText(e)
  }
}
watch(
  () => app.selected,
  () => {
    action.value = ''
    version.value = ''
  },
)
watch([hours, () => app.selected, action, version], load)
onMounted(() => {
  void load()
  interval = window.setInterval(() => {
    if (!document.hidden) void load()
  }, 30000)
})
onUnmounted(() => {
  clearInterval(interval)
  request++
})
function resetFilters() {
  action.value = ''
  version.value = ''
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>数据总览</h1>
      <p>
        查看站点验证流量与风控效果
        <span v-if="data" class="updated">更新于 {{ time(data.to).slice(-8) }}</span>
      </p>
    </div>
    <div class="tools">
      <select v-model="app.selected" aria-label="站点筛选">
        <option v-if="owner" value="">全部站点</option>
        <option v-for="s in app.sites" :value="s.id" :key="s.id">{{ s.name }}</option>
      </select>
      <select v-model.number="hours" aria-label="时间范围">
        <option :value="24">最近 24 小时</option>
        <option :value="168">最近 7 天</option>
        <option :value="720">最近 30 天</option>
      </select>
      <button
        class="btn"
        @click="advanced = !advanced"
        :class="{ highlight: advanced || action || version }"
      >
        <ListFilter />
        筛选
      </button>
    </div>
  </div>
  <div class="dashboard-grid">
    <div v-if="advanced" class="card tools pad">
      <select v-model="action" aria-label="业务动作">
        <option value="">全部动作</option>
        <option v-for="a in actions" :key="a">{{ a }}</option>
      </select>
      <input
        type="number"
        aria-label="策略版本"
        placeholder="策略版本"
        min="1"
        v-model.lazy="version"
        style="max-width: 135px"
      />
      <button class="link" @click="resetFilters">重置筛选</button>
    </div>
    <div v-if="error" class="notice danger">
      {{ error }}
      <button class="link" @click="load">重试</button>
    </div>
    <div v-if="!data && !error" class="empty">
      <LoaderCircle class="spin" />
      正在读取统计
    </div>
    <template v-if="data">
      <div class="stats">
        <article class="card stat" v-for="item in cards" :key="item.name">
          <div class="spread">
            <span>{{ item.name }}</span>
            <span class="stat-icon" :class="item.color"><component :is="item.icon" /></span>
          </div>
          <strong>
            {{ item.value }}
            <em v-if="item.unit">{{ item.unit }}</em>
          </strong>
          <p>{{ item.desc }}</p>
        </article>
      </div>
      <div class="split">
        <Trend :points="data.points" :hours="hours" />
        <section class="card funnel">
          <div class="card-head">
            <h2>验证漏斗</h2>
            <span class="small muted">占签发量</span>
          </div>
          <div class="stages">
            <div v-for="(s, i) in funnel" :key="s">
              <div class="spread">
                <span>{{ stages[s] }}</span>
                <div>
                  <b>{{ fmt(counts[s]) }}</b>
                  <span>{{ percent(counts[s], counts.issued) }}</span>
                </div>
              </div>
              <div class="bar">
                <div
                  :style="{
                    '--ratio': counts.issued ? counts[s] / counts.issued : 0,
                    background: ['#315af1', '#6186ff', '#36b8c4', '#13b293'][i],
                  }"
                ></div>
              </div>
            </div>
          </div>
          <div class="foot-note">
            按签发时间统计。业务完成含独立核验完成 {{ counts.alternative || 0 }} 次，按操作去重。
          </div>
        </section>
      </div>
      <section class="card">
        <div class="card-head">
          <h2>最近验证</h2>
          <a class="link" href="#events">
            全部日志
            <ChevronRight />
          </a>
        </div>
        <EventTable :rows="rows" mini />
        <div v-if="!rows.length && app.demo" class="try">
          <a class="btn" :href="app.origin">
            体验验证
            <ExternalLink />
          </a>
        </div>
      </section>
      <div class="split bottom">
        <section class="card">
          <div class="card-head">
            <h2>风险与体验</h2>
            <a class="link" href="#analysis">
              查看分析
              <ChevronRight />
            </a>
          </div>
          <div class="quality">
            <div>
              <span>到期未解出率</span>
              <strong>{{ percent(counts.abandoned, counts.issued) }}</strong>
              <small>到期未完成计算</small>
            </div>
            <div>
              <span>复核覆盖率</span>
              <strong>{{ percent(counts.reviewed, counts.verified) }}</strong>
              <small>{{ counts.reviewed }} 次人工或业务复核</small>
            </div>
            <div>
              <span>已复核滥用率</span>
              <strong>{{ percent(counts.abuse, counts.reviewed) }}</strong>
              <small>{{ counts.reviewed ? counts.abuse + ' 次确认滥用' : '暂无复核反馈' }}</small>
            </div>
          </div>
          <div class="devices">
            <span>所选范围内最近 5,000 条成功计算记录 · 客户端上报</span>
            <div class="spread" v-for="(n, k) in { desktop: '桌面端计算', mobile: '移动端计算' }" :key="k">
              <span>{{ n }}</span>
              <span>
                {{
                  data.timings[k]
                    ? 'P50 ' + data.timings[k]!.p50 + ' ms　 P95 ' + data.timings[k]!.p95 + ' ms'
                    : '暂无样本'
                }}
              </span>
            </div>
          </div>
        </section>
        <section class="card">
          <div class="card-head">
            <h2>规则命中</h2>
            <a class="link" href="#policy">
              查看策略
              <ChevronRight />
            </a>
          </div>
          <div v-if="rules.length" class="rule-list">
            <div v-for="([k, n], i) in rules" :key="k" class="spread">
              <span>
                <i>{{ i + 1 }}</i>
                {{ reasons[k] || k }}
              </span>
              <b>{{ fmt(n) }} 次</b>
            </div>
          </div>
          <div v-else class="empty">
            <ChartNoAxesColumn />
            暂无规则命中记录
          </div>
        </section>
      </div>
      <section v-if="data.health" class="card health">
        <div class="card-head">
          <h2>
            服务运行状况
            <small class="muted">全站近 10 分钟</small>
          </h2>
          <a class="link" href="#monitor">
            实时监控
            <ChevronRight />
          </a>
        </div>
        <div class="health-grid">
          <div v-for="(title, k) in { issue: '挑战签发', solve: '答案验证', verify: '票据核销' }" :key="k">
            <span>{{ title }} P95</span>
            <b>{{ data.health.p95[k] != null ? data.health.p95[k].toFixed(2) + ' ms' : '—' }}</b>
          </div>
          <div>
            <span>服务错误 / 请求</span>
            <b :class="{ danger: data.health.failures }">
              {{ data.health.failures }} / {{ data.health.requests }}
            </b>
          </div>
          <div>
            <span>数据库忙</span>
            <b :class="{ danger: data.health.busy }">{{ data.health.busy }} 次</b>
          </div>
          <div>
            <span>当前 WAL</span>
            <b>{{ size(data.health.wal) }}</b>
          </div>
        </div>
      </section>
      <div v-if="backup" class="card backup-strip spread wrap">
        <div class="row">
          <HardDrive />
          <div>
            <b>{{ backup.at ? '最近可用备份　' + time(backup.at) : '尚无可用备份' }}</b>
            <p class="small" :class="{ danger: backup.caution }">{{ backup.state }}</p>
          </div>
        </div>
        <a class="link" href="#backups">
          管理备份
          <ArrowRight />
        </a>
      </div>
    </template>
  </div>
</template>
<style scoped>
.updated {
  padding-left: 13px;
  margin-left: 13px;
  border-left: 1px solid #d7dfeb;
  font-size: 12px;
  color: #8794aa;
}
.highlight {
  color: var(--primary);
  border-color: #b8caff;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 18px;
}
.stat {
  padding: 17px 21px 19px;
}
.stat .spread {
  font-size: 13px;
  color: #52627c;
  font-weight: 500;
}
.stat-icon {
  display: grid;
  place-items: center;
  border-radius: 10px;
  width: 35px;
  height: 35px;
}
.stat-icon svg {
  width: 18px;
  height: 18px;
}
.stat-icon.blue {
  color: #315af1;
  background: #edf2ff;
}
.stat-icon.mint {
  color: #02a486;
  background: #e4f8f2;
}
.stat-icon.orange {
  color: #e08527;
  background: #fff3e4;
}
.stat-icon.purple {
  color: #8154ed;
  background: #f3edff;
}
.stat strong {
  font-variant-numeric: tabular-nums;
  display: block;
  font-size: 31px;
  letter-spacing: -0.04em;
  margin: 2px 0 5px;
  line-height: 1.35;
}
.stat strong em {
  font-style: normal;
  font-size: 15px;
  letter-spacing: 0;
  margin-left: 5px;
}
.stat p {
  font-size: 12px;
  white-space: pre-wrap;
}
.split {
  display: grid;
  gap: 20px;
  grid-template-columns: 1.86fr minmax(320px, 1fr);
}
.stages {
  display: grid;
  gap: 19px;
  padding: 8px 23px 20px;
}
.stages .spread {
  font-size: 13px;
  color: var(--dim);
  margin-bottom: 7px;
}
.stages .spread b {
  color: var(--fg);
  font-variant-numeric: tabular-nums;
}
.stages .spread div span {
  display: inline-block;
  min-width: 65px;
  text-align: right;
  color: var(--gray);
  font-size: 12px;
}
.bar {
  height: 7px;
  border-radius: 5px;
  background: #edf1f7;
  overflow: hidden;
}
.bar div {
  height: 100%;
  border-radius: 5px;
  transform-origin: left;
  transform: scaleX(var(--ratio));
  transition: transform 300ms var(--ease-out);
  @starting-style {
    transform: scaleX(0);
  }
}
.foot-note {
  margin: 0 23px 18px;
  font-size: 12px;
  color: var(--gray);
}
.try {
  margin-top: -36px;
  text-align: center;
  padding-bottom: 26px;
}
.quality {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  margin: 4px 22px 19px;
  gap: 12px;
}
.quality > div {
  display: grid;
  gap: 4px;
  font-size: 13px;
  color: var(--gray);
}
.quality strong {
  font-size: 23px;
  color: var(--fg);
}
.quality small {
  font-size: 11px;
}
.devices {
  margin: 0 22px 18px;
  padding-top: 14px;
  border-top: 1px solid var(--line);
  display: grid;
  gap: 9px;
  color: var(--gray);
  font-size: 12px;
}
.rule-list {
  display: grid;
  gap: 16px;
  font-size: 13px;
  color: var(--dim);
  padding: 4px 22px 22px;
}
.rule-list i {
  display: inline-block;
  font-size: 11px;
  font-style: normal;
  text-align: center;
  line-height: 20px;
  width: 20px;
  margin-right: 11px;
  border-radius: 5px;
  background: var(--active);
  color: var(--brand);
}
.health-grid {
  padding: 0 22px 20px;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(128px, 1fr));
  gap: 18px;
}
.health-grid > div {
  display: grid;
  gap: 6px;
  font-size: 12px;
  color: var(--gray);
}
.health-grid b {
  font-size: 16px;
  color: var(--fg);
  font-variant-numeric: tabular-nums;
}
.health-grid .danger {
  color: var(--bad);
}
.backup-strip {
  padding: 18px 22px;
  font-size: 13px;
}
.backup-strip .row {
  gap: 14px;
}
.backup-strip svg {
  color: var(--primary);
}
@media (max-width: 1160px) {
  .stats {
    gap: 13px;
  }
  .stat {
    padding: 15px;
  }
  .split {
    grid-template-columns: 1.55fr minmax(290px, 1fr);
    gap: 15px;
  }
}
@media (max-width: 830px) {
  .stats {
    grid-template-columns: 1fr 1fr;
  }
  .split {
    grid-template-columns: minmax(0, 1fr);
  }
}
@media (max-width: 600px) {
  .stats {
    gap: 11px;
  }
  .stat {
    padding: 13px;
  }
  .stat .spread {
    font-size: 12px;
  }
  .stat-icon {
    width: 27px;
    height: 27px;
    border-radius: 7px;
  }
  .stat-icon svg {
    width: 15px;
    height: 15px;
  }
  .stat strong {
    font-size: 26px;
  }
  .stat p {
    font-size: 11px;
  }
  .updated {
    display: none;
  }
  .quality {
    margin-inline: 16px;
  }
  .quality > div {
    font-size: 12px;
  }
}
</style>
