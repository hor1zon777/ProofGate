<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import { ref, watch, computed } from 'vue'
import Evaluation from './Evaluation.vue'
import { app, api, errorText, siteLabel, time } from './app'

const props = defineProps<{ site: string; action: string; version: string; hours: number }>()
const mature = ref(false)
const targetSite = computed(() => app.sites.find((v) => v.id === props.site))
type Rate = number | null
interface Cohort {
  site: string
  action: string
  version: number
  arm: string
  first: number
  last: number
  sample: number
  issued: number
  reviewed: number
  normal: number
  normalIssued: number
  normalCompleted: number
  normalTimeout: number
  allTimeoutRate: Rate
  timeouts: number
  costCoverage: Rate
  pending: number
  hard: number
  alternative: number
  failed: number
  abandoned: number
  completed: number
  falseReject: number
  normalStepUp: number
  abuse: number
  intercepted: number
  coverage: number
  completionRate: Rate
  timeoutRate: Rate
  falseRejectRate: Rate
  abuseRate: Rate
  insufficient: boolean
  costSamples: number
  computePerThousand: Rate
  smsPerThousand: Rate
  costPerValidRegistration: Rate
  smsMicros: Rate
}
type Report = { items: Cohort[]; minimum: number; truncated: boolean; from: number; to: number }
const split = ref('version'),
  report = ref<Report>(),
  error = ref(''),
  pending = ref(false)
const chosen = ref(''),
  baseline = ref('')
const arms: Record<string, string> = {
  all: '全量',
  control: '对照组',
  treatment: '生效组',
  unassigned: '未分组',
}
const key = (r: Cohort) => [r.site, r.action, r.version, r.arm].join('/')
const label = (r: Cohort) => siteLabel(r.site) + ' · ' + r.action + ' · v' + r.version + ' ' + arms[r.arm]
const pct = (n: Rate) => (n === null ? '数据不足' : (100 * n).toFixed(1) + '%')
const money = (n: Rate) =>
  n === null ? '—' : '¥' + n.toLocaleString('zh-CN', { maximumFractionDigits: 6 })
const selected = computed(() => report.value?.items.find((v) => key(v) === chosen.value))
const references = computed(() => {
  const r = selected.value
  if (!r) return []
  return report.value!.items.filter(
    (x) =>
      x.site === r.site &&
      x.action === r.action &&
      (split.value === 'version'
        ? x.version < r.version
        : x.version === r.version && x.arm === 'control' && r.arm === 'treatment'),
  )
})
const prior = computed(() => references.value.find((x) => key(x) === baseline.value))
const comparison = computed(() => {
  const r = selected.value,
    b = prior.value
  if (!r || !b) return []
  return [
    ['决策样本', String(b.sample), String(r.sample)],
    ['复核覆盖率', pct(b.coverage), pct(r.coverage)],
    ['正常完成率', pct(b.completionRate), pct(r.completionRate)],
    ['全部签发超时率', pct(b.allTimeoutRate), pct(r.allTimeoutRate)],
    ['待反馈 / 签发', b.pending + ' / ' + b.issued, r.pending + ' / ' + r.issued],
    [
      '费用覆盖率',
      b.costCoverage === null ? '—' : pct(b.costCoverage),
      r.costCoverage === null ? '—' : pct(r.costCoverage),
    ],
    ['正常计算超时率', pct(b.timeoutRate), pct(r.timeoutRate)],
    ['已复核滥用率', pct(b.abuseRate), pct(r.abuseRate)],
    ['已确认滥用受限', b.intercepted + ' / ' + b.abuse, r.intercepted + ' / ' + r.abuse],
    ['正常误拒率', pct(b.falseRejectRate), pct(r.falseRejectRate)],
    ['千次请求计算成本', money(b.computePerThousand), money(r.computePerThousand)],
    ['千次请求短信费用', money(b.smsPerThousand), money(r.smsPerThousand)],
    ...(r.action === 'register'
      ? [['每次有效注册成本', money(b.costPerValidRegistration), money(r.costPerValidRegistration)]]
      : []),
  ]
})
const delta = computed(() => {
  const a = selected.value,
    b = prior.value
  if (
    !a ||
    !b ||
    a.computePerThousand == null ||
    b.computePerThousand == null ||
    a.smsPerThousand == null ||
    b.smsPerThousand == null
  )
    return null
  return b.computePerThousand + b.smsPerThousand - a.computePerThousand - a.smsPerThousand
})
watch(references, (list) => {
  baseline.value = list[0] ? key(list[0]) : ''
})
let seq = 0
async function load() {
  const id = ++seq
  if (mature.value) {
    pending.value = false
    report.value = undefined
    error.value = ''
    return
  }
  pending.value = true
  error.value = ''
  report.value = undefined
  try {
    const q = new URLSearchParams({
      section: 'experiments',
      site: props.site,
      action: props.action,
      version: props.version,
      hours: String(props.hours),
      split: split.value,
    })
    const result = await api<Report>('analysis?' + q)
    if (id !== seq) return
    report.value = result
    const first = result.items.find((x) => x.arm === 'treatment') || result.items[0]
    chosen.value = first ? key(first) : ''
  } catch (e) {
    if (id === seq) error.value = errorText(e)
  } finally {
    if (id === seq) pending.value = false
  }
}
watch(() => [props.site, props.action, props.version, props.hours, split.value, mature.value], load, {
  immediate: true,
})
</script>
<template>
  <div class="segment" role="group" aria-label="观察期">
    <button :aria-pressed="!mature" :class="{ on: !mature }" @click="mature = false">实时决策</button>
    <button :aria-pressed="mature" :class="{ on: mature }" @click="mature = true">过观察期</button>
  </div>
  <template v-if="mature">
    <p class="notice">使用发布评估的固定 30 天窗口和最新两版，忽略上方周期及版本筛选。可按动作筛选。</p>
    <Evaluation
      v-if="targetSite"
      :key="targetSite.id + ':' + action"
      :site="targetSite"
      :action="action"
      analysis
    />
    <p v-else class="card pad">请选择站点查看回滚依据。</p>
  </template>
  <section v-else class="card pad stack" :aria-busy="pending">
    <div class="spread wrap">
      <h2>风控对照实验</h2>
      <AdminSelect v-model="split" aria-label="对照方式">
        <option value="version">策略版本前后对比</option>
        <option value="rollout">同版本灰度对照</option>
      </AdminSelect>
    </div>
    <LoadingStatus v-if="pending" class="small">正在汇总决策与业务反馈</LoadingStatus>
    <p v-if="error" class="notice danger">{{ error }}</p>
    <template v-if="report">
      <p class="small">
        含硬限制和仍在观察期的请求。{{ time(report.from) }} 至 {{ time(report.to) }} ·
        {{
          split === 'version'
            ? '比较同一站点和动作的不同策略版本。清空版本筛选可查看历史基线。'
            : '按决策时的会话灰度分组，硬限制、无分组信息和非灰度请求单列。'
        }}
      </p>
      <div v-if="selected" class="form-grid">
        <label class="field">
          评估对象
          <AdminSelect v-model="chosen">
            <option v-for="r in report.items" :key="key(r)" :value="key(r)">{{ label(r) }}</option>
          </AdminSelect>
        </label>
        <label class="field">
          对照基线
          <AdminSelect v-model="baseline" :disabled="!references.length">
            <option v-if="!references.length" value="">没有可比基线</option>
            <option v-for="r in references" :key="key(r)" :value="key(r)">{{ label(r) }}</option>
          </AdminSelect>
        </label>
      </div>
      <div v-else class="notice">当前范围暂无决策</div>
      <div v-if="selected && prior" class="table-wrap comparison">
        <table>
          <thead>
            <tr>
              <th>指标</th>
              <th>基线</th>
              <th>评估对象</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="line in comparison" :key="line[0]">
              <td>{{ line[0] }}</td>
              <td data-title="基线">{{ line[1] }}</td>
              <td data-title="评估对象">{{ line[2] }}</td>
            </tr>
          </tbody>
        </table>
        <p class="notice" v-if="delta !== null">
          相对 {{ label(prior) }}，{{ label(selected) }} 每千次请求的计算和短信合计费用{{
            delta >= 0 ? '减少' : '增加'
          }}
          {{ money(Math.abs(delta)) }}。仅比较已观测费用，流量和样本构成可能不同。
        </p>
        <p class="notice" v-else>费用回传不完整或样本不足，暂不估算节省金额。</p>
      </div>
      <p v-if="report.truncated" class="notice warn">仅显示前 500 组，请缩小站点或动作范围。</p>
    </template>
  </section>
  <template v-if="report?.items.length">
    <section class="card report-card">
      <div class="card-head">
        <div>
          <h2>用户影响与已确认滥用</h2>
          <p>
            人工复核优先于业务反馈。除复核和费用覆盖率外，各比例的分母至少需要
            {{ report.minimum }} 条。复核数据不能推算全量误判率。
          </p>
        </div>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>分组</th>
              <th>样本 / 复核覆盖</th>
              <th>正常完成率</th>
              <th>全部 / 正常超时率</th>
              <th>已复核滥用率</th>
              <th>正常误拒率</th>
              <th>正常追加验证</th>
              <th>待反馈 / 签发</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in report.items" :key="key(v)">
              <td>
                <b>{{ label(v) }}</b>
                <small>{{ time(v.first, true) }} – {{ time(v.last, true) }}</small>
              </td>
              <td data-title="样本 / 复核">
                {{ v.sample }} · {{ pct(v.coverage) }}
                <small>复核 {{ v.reviewed }} 条 · 硬限制 {{ v.hard }} 条</small>
              </td>
              <td data-title="正常完成">
                {{ pct(v.completionRate) }}
                <small>{{ v.normalCompleted }} / {{ v.normal }}</small>
              </td>
              <td data-title="全部 / 正常超时">
                {{ pct(v.allTimeoutRate) }}
                <small>全部 {{ v.timeouts }} / {{ v.issued }}</small>
                {{ pct(v.timeoutRate) }}
                <small>正常 {{ v.normalTimeout }} / {{ v.normalIssued }}</small>
              </td>
              <td data-title="已复核滥用">
                {{ pct(v.abuseRate) }}
                <small>{{ v.abuse }} 条 · 限制 {{ v.intercepted }}</small>
              </td>
              <td data-title="正常误拒">
                {{ pct(v.falseRejectRate) }}
                <small>{{ v.falseReject }} / {{ v.normal }}</small>
              </td>
              <td data-title="正常追加验证">{{ v.normalStepUp }}</td>
              <td data-title="待反馈 / 签发">
                {{ v.pending }} / {{ v.issued }}
                <small>独立完成 {{ v.alternative }}</small>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <section class="card report-card">
      <div class="card-head">
        <div>
          <h2>业务成本</h2>
          <p>
            费用以人民币计。每千次按全部决策请求折算，未签发请求不产生 PoW 费用。每组至少
            {{ report.minimum }} 次签发且费用回传完整，才展示标准化成本。有效注册仅计 register
            动作中已确认正常且已完成的样本。
          </p>
        </div>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>分组</th>
              <th>回传 / 签发</th>
              <th>计算 / 千次</th>
              <th>已回传短信费</th>
              <th>短信 / 千次</th>
              <th>每次有效注册</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="v in report.items" :key="key(v)">
              <td>{{ label(v) }}</td>
              <td data-title="回传 / 签发">
                {{ v.costSamples }} / {{ v.issued }}
                <small>{{ v.costCoverage === null ? '—' : pct(v.costCoverage) }}</small>
              </td>
              <td data-title="计算 / 千次">{{ money(v.computePerThousand) }}</td>
              <td data-title="已回传短信费">
                {{ money(v.smsMicros === null ? null : v.smsMicros / 1e6) }}
              </td>
              <td data-title="短信 / 千次">{{ money(v.smsPerThousand) }}</td>
              <td data-title="每次有效注册">{{ money(v.costPerValidRegistration) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </template>
</template>
<style scoped>
select {
  max-width: 100%;
}
.field {
  min-width: 0;
}
td:first-child {
  max-width: 260px;
  white-space: normal;
  overflow-wrap: anywhere;
}
@media (max-width: 760px) {
  .comparison tbody tr {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .comparison td:first-child {
    grid-column: 1/-1;
    font-weight: 600;
  }
  .comparison td[data-title]::before {
    content: attr(data-title);
    display: block;
    font-size: 12px;
    color: var(--gray);
  }
}
</style>
