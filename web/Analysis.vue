<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ChartNoAxesColumn, LoaderCircle, ArrowRight, Info, SlidersHorizontal } from '@lucide/vue'
import { api, app, owner, errorText, reasons, siteLabel } from './app'
import Reconciliation from './Reconciliation.vue'
import Experiments from './Experiments.vue'
const tabs = {
  business: '业务转化',
  risk: '风险分布',
  rules: '规则效果',
  devices: '设备与计算',
  experiments: '对照与成本',
  billing: '费用对账',
}
const dims = {
  tier: '移动端分档',
  profile: '算法版本',
  power: '调度模式',
  device: '设备类型',
  browser: '浏览器',
  platform: '操作系统',
  algorithm: '计算算法',
}
type Section = keyof typeof tabs
type Cell = {
  name: string
  total: number
  solved: number
  resource: number
  network: number
  phases: Record<string, { n: number; p95: number }>
  timeout: number
  unsupported: number
  failed: number
  cancelled: number
  unreported: number
  pending: number
  waiting: { n: number; p50: number | null; p95: number | null }
  timing: { n: number; p50: number | null; p95: number | null }
}
type Group = {
  site: string
  action: string
  name: string
  effect: string
  total: number
  issued: number
  solved: number
  verified: number
  completed: number
  alternative: number
  failed: number
  explicitAbandon: number
  pending: number
  abandoned: number
  timeout: number
  normal: number
  abuse: number
}
type Report = { items: Group[]; observed?: { name: string; total: number }[] }
type Devices = Record<keyof typeof dims | 'total', Cell[]>
const effects: Record<string, string> = {
  allow: '常规验证',
  boost: '提高难度',
  step_up: '追加验证',
  deny: '拒绝请求',
  hard: '硬性限制',
}
const deviceNames: Record<string, string> = {
  limited: '移动端 · 低内存提示',
  lowPower: '低功耗',
  regular: '普通',
  unknown: '未知',
  Unknown: '未知',
  mobile: '移动端',
  desktop: '桌面端',
  Other: '其他',
  WeChat: '微信',
}
const color: Record<string, string> = {
  allow: '#3d64ed',
  boost: '#1bb79c',
  step_up: '#9e77ed',
  deny: '#e05764',
  hard: '#e5a144',
}
const tab = ref<Section>('business'),
  dim = ref<keyof typeof dims>('device')
const hours = ref(24),
  action = ref(''),
  version = ref(''),
  loading = ref(false),
  error = ref(''),
  showFilters = ref(false)
const report = ref<Report>(),
  devices = ref<Devices>()
const actions = computed(() =>
  Array.from(
    new Set(app.sites.filter((s) => !app.selected || s.id === app.selected).flatMap((s) => s.actions)),
  ),
)
const fmt = (n: number) => n.toLocaleString('zh-CN')
const pct = (n: number, total: number) => (total ? +((n * 100) / total).toFixed(1) + '%' : '—')
const latency = (n: number | null) => (n == null ? '—' : n + ' ms')
const name = (v: string) => reasons[v] || v.replace(/^custom\//, '')
const totals = computed(() => {
  const result = {
    issued: 0,
    verified: 0,
    completed: 0,
    solved: 0,
    total: 0,
    normal: 0,
    abuse: 0,
    escalated: 0,
    affected: 0,
  }
  for (const row of report.value?.items || []) {
    result.issued += row.issued || 0
    result.verified += row.verified
    result.completed += row.completed
    result.solved += row.solved || 0
    result.total += row.total || 0
    result.normal += row.normal
    result.abuse += row.abuse
    if (['deny', 'step_up', 'hard'].includes(row.effect)) {
      result.escalated += row.total
      result.affected += row.normal
    }
  }
  return result
})
const summary = computed(() => {
  const t = totals.value
  if (tab.value === 'business')
    return [
      ['签发操作', fmt(t.issued), '按签发时间统计'],
      ['完成计算', pct(t.solved, t.issued), fmt(t.solved) + ' 次'],
      ['业务复验', pct(t.verified, t.issued), fmt(t.verified) + ' 次'],
      [
        '已回传完成',
        fmt(t.completed),
        t.completed ? '占已签发的 ' + pct(t.completed, t.issued) : '暂无完成反馈',
      ],
    ]
  if (tab.value === 'devices') {
    const d = devices.value?.total?.[0]
    const n = d ? d.total - d.pending - d.unreported : 0
    return [
      ['有结果的挑战', fmt(n), '成功或上报终态'],
      ['成功计算 P95', latency(d?.timing.p95 ?? null), '共 ' + fmt(d?.solved || 0) + ' 次成功'],
      ['上报超时率', pct(d?.timeout || 0, n), fmt(d?.timeout || 0) + ' 次超时'],
      ['到期无结果', fmt(d?.unreported || 0), '仍在有效期内 ' + fmt(d?.pending || 0) + ' 次'],
    ]
  }
  return [
    ['记录的决策', fmt(t.total), '仅统计 v1.2 及以后记录'],
    ['拒绝或追加验证', fmt(t.escalated), '占全部决策 ' + pct(t.escalated, t.total)],
    ['有复核结论', fmt(t.normal + t.abuse), '覆盖率 ' + pct(t.normal + t.abuse, t.total)],
    [
      '正常样本受限率',
      pct(t.affected, t.normal),
      t.normal ? fmt(t.affected) + ' / ' + fmt(t.normal) + ' 条已确认正常' : '无已确认正常样本',
    ],
  ]
})
const active = computed(() =>
  tab.value === 'devices' ? devices.value?.total?.length : report.value?.items.length,
)
let seq = 0
async function load() {
  const stamp = ++seq
  if (tab.value === 'experiments' || tab.value === 'billing') {
    error.value = ''
    loading.value = false
    return
  }
  const q = new URLSearchParams({
    section: tab.value,
    site: app.selected,
    hours: String(hours.value),
    action: action.value,
    version: version.value,
  })
  loading.value = true
  error.value = ''
  report.value = undefined
  devices.value = undefined
  try {
    const result = await api<Devices | Report>('analysis?' + q)
    if (seq !== stamp) return
    if ('items' in result) report.value = result
    else devices.value = result
  } catch (e) {
    if (stamp === seq) error.value = errorText(e)
  } finally {
    if (stamp === seq) loading.value = false
  }
}
function reset() {
  action.value = ''
  version.value = ''
}
watch(() => app.selected, reset)
watch([tab, hours, action, version, () => app.selected], load)
onMounted(load)
</script>
<template>
  <div class="page-head">
    <div>
      <h1>分析报告</h1>
      <p>按业务、决策和计算环境比较验证表现。</p>
    </div>
    <div class="tools">
      <select v-model="app.selected" aria-label="分析站点">
        <option value="" v-if="owner">全部站点</option>
        <option v-for="s in app.sites" :value="s.id" :key="s.id">{{ s.name }}</option>
      </select>
      <select v-model.number="hours" aria-label="分析周期">
        <option :value="24">最近 24 小时</option>
        <option :value="168">最近 7 天</option>
        <option :value="720">最近 30 天</option>
      </select>
      <button class="btn" @click="showFilters = !showFilters">
        <SlidersHorizontal />
        筛选
      </button>
    </div>
  </div>
  <div class="stack">
    <div v-if="showFilters" class="card pad tools">
      <select v-model="action" aria-label="选择动作">
        <option value="">所有动作</option>
        <option v-for="a in actions" :key="a">{{ a }}</option>
      </select>
      <input
        v-if="tab !== 'billing'"
        v-model.lazy="version"
        type="number"
        min="1"
        placeholder="策略版本"
        style="max-width: 140px"
      />
      <button class="link" @click="reset">重置</button>
    </div>
    <div class="spread wrap">
      <div class="segment wrap">
        <button v-for="(v, k) in tabs" :key="k" :class="{ on: tab === k }" @click="tab = k">{{ v }}</button>
      </div>
      <a href="#policy" class="link">
        风控策略
        <ArrowRight />
      </a>
    </div>
    <Reconciliation v-if="tab === 'billing'" :site="app.selected" :action="action" :hours="hours" />
    <Experiments
      v-else-if="tab === 'experiments'"
      :site="app.selected"
      :action="action"
      :version="String(version || '')"
      :hours="hours"
    />
    <div v-else-if="error" class="notice danger">
      {{ error }}
      <button @click="load" class="link">重试</button>
    </div>
    <div v-else-if="loading" class="empty">
      <LoaderCircle class="spin" />
      正在汇总数据
    </div>
    <template v-else>
      <div class="kpis">
        <article class="card kpi" v-for="card of summary" :key="card[0]">
          <span>{{ card[0] }}</span>
          <strong>{{ card[1] }}</strong>
          <small>{{ card[2] }}</small>
        </article>
      </div>
      <section class="card report-card">
        <div class="card-head">
          <div>
            <h2>{{ tabs[tab] }}</h2>
            <p v-if="tab === 'business'">按站点和业务动作汇总。未回传完成的业务不代表失败。</p>
            <p v-else-if="tab === 'devices'">成功计算耗时来自客户端，按所选时间范围内全部成功样本统计。</p>
            <p v-else>优先使用人工复核结论，其次使用业务反馈。未知结论不计入正常或滥用样本。</p>
          </div>
          <select v-if="devices" aria-label="设备维度" v-model="dim">
            <option v-for="(v, k) in dims" :key="k" :value="k">{{ v }}</option>
          </select>
        </div>
        <div v-if="!active" class="empty">
          <ChartNoAxesColumn />
          当前范围暂无数据
        </div>
        <div v-else-if="devices" class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{{ dims[dim] }}</th>
                <th>成功</th>
                <th>计算超时</th>
                <th>资源 / 网络</th>
                <th>失败</th>
                <th>不支持</th>
                <th>取消</th>
                <th>到期无结果</th>
                <th>计算 P50</th>
                <th>计算 P95</th>
                <th>等待 P95</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v of devices[dim]" :key="v.name">
                <td>
                  <b>{{ deviceNames[v.name] || v.name }}</b>
                </td>
                <td data-title="成功">{{ fmt(v.solved) }}</td>
                <td data-title="计算超时">{{ v.timeout }}</td>
                <td data-title="资源 / 网络">{{ v.resource }} / {{ v.network }}</td>
                <td data-title="失败">{{ v.failed }}</td>
                <td data-title="不支持">{{ v.unsupported }}</td>
                <td data-title="取消">{{ v.cancelled }}</td>
                <td data-title="到期无结果">{{ v.unreported }}</td>
                <td data-title="计算 P50">{{ latency(v.timing.p50) }}</td>
                <td data-title="计算 P95">{{ latency(v.timing.p95) }}</td>
                <td data-title="等待 P95">
                  {{ latency(v.waiting.p95) }}
                  <small>{{ v.waiting.n }} 条</small>
                  <details v-if="v.phases.issue">
                    <summary>阶段 P95</summary>
                    <small
                      v-for="(label, k) in {
                        issue: '获取',
                        wasm: 'WASM 加载',
                        pause: '暂停',
                        verify: '验算等待',
                      }"
                      :key="k"
                    >
                      {{ label }} {{ latency(v.phases[k]?.p95 ?? null) }}
                    </small>
                  </details>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else-if="tab === 'business' && report" class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>站点 / 动作</th>
                <th>签发</th>
                <th>求解</th>
                <th>复验</th>
                <th>业务完成 / 独立完成</th>
                <th>失败 / 放弃 / 未知</th>
                <th>超时上报</th>
                <th>到期未求解</th>
                <th>已复核滥用</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v of report.items" :key="v.site + ':' + v.action">
                <td>
                  <b>{{ siteLabel(v.site) }}</b>
                  <small class="mono">{{ v.action }}</small>
                </td>
                <td data-title="签发">{{ fmt(v.issued) }}</td>
                <td data-title="求解">{{ fmt(v.solved) }}</td>
                <td data-title="复验">{{ fmt(v.verified) }}</td>
                <td data-title="业务完成 / 独立完成">{{ fmt(v.completed) }} / {{ v.alternative }}</td>
                <td data-title="失败 / 放弃 / 未知">
                  {{ v.failed }} / {{ v.explicitAbandon }} / {{ v.pending }}
                </td>
                <td data-title="超时上报">{{ v.timeout }}</td>
                <td data-title="到期未求解">{{ v.abandoned }}</td>
                <td data-title="已复核滥用">
                  {{ v.normal + v.abuse ? v.abuse + ' / ' + (v.normal + v.abuse) : '无反馈' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <template v-else-if="report">
          <div class="risk-area" v-if="tab === 'risk'">
            <div class="risk-track">
              <span
                v-for="v in report.items"
                :key="v.name"
                :style="{ width: (100 * v.total) / totals.total + '%', background: color[v.effect] }"
                :title="effects[v.effect] + ' ' + pct(v.total, totals.total)"
              ></span>
            </div>
            <div class="tools">
              <div v-for="v in report.items" :key="v.name" class="row muted small">
                <i class="dot" :style="{ background: color[v.effect] }" />
                {{ effects[v.effect] }} {{ pct(v.total, totals.total) }}
              </div>
            </div>
          </div>
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{{ tab === 'risk' ? '处置' : '规则' }}</th>
                  <th v-if="tab === 'rules'">处置</th>
                  <th>命中</th>
                  <th>复验</th>
                  <th>正常</th>
                  <th>滥用</th>
                  <th>正常占复核</th>
                  <th>复核覆盖率</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="v in report.items" :key="v.name + '/' + v.effect">
                  <td>
                    <b>{{ tab === 'risk' ? effects[v.effect] : name(v.name) }}</b>
                  </td>
                  <td data-title="处置" v-if="tab === 'rules'">{{ effects[v.effect] }}</td>
                  <td data-title="命中">{{ fmt(v.total) }}</td>
                  <td data-title="复验">{{ v.verified }}</td>
                  <td data-title="正常">{{ v.normal }}</td>
                  <td data-title="滥用">{{ v.abuse }}</td>
                  <td data-title="正常占复核">{{ pct(v.normal, v.normal + v.abuse) }}</td>
                  <td data-title="复核覆盖率">{{ pct(v.normal + v.abuse, v.total) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
      </section>
      <div v-if="report?.observed?.length" class="card pad stack">
        <h2>观察命中</h2>
        <div class="spread" v-for="item in report.observed" :key="item.name">
          <span>{{ name(item.name) }}</span>
          <b>{{ item.total }} 次</b>
        </div>
      </div>
      <div class="notice" v-if="tab === 'devices'">
        <Info />
        计算耗时统计成功样本的活跃计算时间。等待时间从发起挑战到收到票据，含网络、调度和暂停，仅统计成功回传。旧版计算耗时含调度等待。移动端低内存提示来自浏览器，无法判断真实机型，不参与身份判断。
      </div>
      <div class="notice" v-else-if="tab !== 'business'">
        <Info />
        正常样本受限率按已确认正常的请求中被拒绝或需要追加验证的比例计算。复核样本可能存在偏差，不能直接推算全量误判率。
      </div>
      <p v-if="report?.items.length === 500" class="muted small">
        仅显示最大的 500 个分组，汇总数据按已显示分组计算。请选择具体站点缩小范围。
      </p>
    </template>
  </div>
</template>
<style scoped>
.risk-area {
  padding: 0 22px 20px;
}
.risk-area .tools {
  gap: 20px;
}
.risk-track {
  display: flex;
  overflow: hidden;
  border-radius: 7px;
  height: 14px;
  margin: 12px 0 16px;
}
.report-card td:first-child {
  max-width: 290px;
  white-space: normal;
  overflow-wrap: anywhere;
}
@media (max-width: 530px) {
  .segment {
    width: 100%;
    display: grid;
    grid-template-columns: 1fr 1fr;
  }
  .risk-area .tools {
    gap: 12px;
  }
}
</style>
