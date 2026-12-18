<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import { onMounted, ref } from 'vue'
import { api, time, errorText, type Site } from './app'
type Metrics = {
  first: number
  last: number
  version: number
  normalIssued: number
  normalTimeout: number
  pending: number
  alternative: number
  allCompleted: number
  costSamples: number
  sample: number
  reviewed: number
  normal: number
  completed: number
  issued: number
  timeout: number
  rejected: number
}
type Item = {
  since: number
  cutoff: number
  reason: string
  guard?: { minimum: number; timeoutRise: number; completionDrop: number }
  action: string
  rollout: number
  before: Metrics
  after: Metrics
}
type Total = Pick<Metrics, 'sample' | 'rejected'>
const forecast = ref<Total>(),
  actual = ref<Total>()
const props = defineProps<{ site: Site; action?: string; analysis?: boolean }>()
const rows = ref<Item[]>(),
  error = ref('')
const rate = (n: number, d: number) => (d ? ((100 * n) / d).toFixed(1) + '% (' + n + '/' + d + ')' : '—')
onMounted(async () => {
  try {
    const result = await api<{ items: Item[]; version: number; forecast?: Total; actual?: Total }>(
      props.analysis
        ? 'analysis?section=experiments&window=mature&site=' +
            props.site.id +
            '&action=' +
            encodeURIComponent(props.action || '')
        : 'sites/' + props.site.id + '/evaluation',
    )
    if (result.version !== props.site.version) {
      error.value = '版本已更新，请刷新控制台'
      return
    }
    rows.value = result.items
    forecast.value = result.forecast
    actual.value = result.actual
  } catch (e) {
    error.value = errorText(e)
  }
})
</script>
<template>
  <section class="card" :aria-busy="!rows && !error">
    <div class="card-head">
      <h2>{{ analysis ? '过观察期 · 回滚依据' : '发布后实际结果' }}</h2>
    </div>
    <div v-if="forecast && actual && !analysis" class="note">
      <b>全站追加验证或拒绝占比</b>
      <p>
        发布前 7 天模拟 {{ rate(forecast.rejected, forecast.sample) }} · 当前版本实际
        {{ rate(actual.rejected, actual.sample) }}
      </p>
      <p class="small">含灰度组外流量，按决策即时统计。各取最近 10,000 条可评估记录。</p>
    </div>
    <p class="small note">
      固定比较当前版本与前一版，按当前灰度比例选取近 30 天相同会话分组，比例为 0 时查看全量。每版最多 10,000
      条，排除硬限制及两倍有效期内的请求。正常完成率包含独立核验完成。全部签发超时率用于回滚，正常签发超时率仅统计已确认正常且已签发的挑战。无样本显示
      —。
    </p>
    <p v-if="error" class="notice danger">{{ error }}</p>
    <LoadingStatus v-else-if="!rows" class="empty">正在读取评估结果</LoadingStatus>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>动作 · 分组</th>
            <th>版本</th>
            <th>样本</th>
            <th>复核覆盖率</th>
            <th>正常完成率</th>
            <th>全部签发超时率</th>
            <th>正常签发超时率</th>
            <th>待反馈</th>
            <th>追加验证或拒绝</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="item in rows" :key="item.action">
            <tr v-for="(m, index) in [item.before, item.after]" :key="index">
              <td>
                <b>{{ item.action }} · {{ item.rollout }}%</b>
                <small>{{ time(item.since, true) }} – {{ time(item.cutoff, true) }}</small>
              </td>
              <td>{{ site.version + index > 1 ? 'v' + (site.version - 1 + index) : '—' }}</td>
              <td data-label="样本">
                {{ m.sample }}
                <small v-if="m.first">{{ time(m.first, true) }} – {{ time(m.last, true) }}</small>
              </td>
              <td data-label="复核覆盖率">{{ rate(m.reviewed, m.sample) }}</td>
              <td data-label="正常完成率">{{ rate(m.completed, m.normal) }}</td>
              <td data-label="全部签发超时率">{{ rate(m.timeout, m.issued) }}</td>
              <td data-label="正常签发超时率">{{ rate(m.normalTimeout, m.normalIssued) }}</td>
              <td data-label="待反馈">
                {{ m.pending }} / {{ m.issued }}
                <small>费用回传 {{ m.costSamples }} / {{ m.issued }}</small>
              </td>
              <td data-label="追加验证或拒绝">{{ m.rejected }}</td>
            </tr>
            <tr v-if="item.guard">
              <td colspan="9">
                回滚条件 · 分母至少 {{ item.guard.minimum }} 条 · 正常完成下降
                {{ item.guard.completionDrop }} 或全部签发超时上升 {{ item.guard.timeoutRise }} 个百分点，0
                表示关闭该项。{{
                  item.reason === 'timeout_rise'
                    ? '触发超时条件'
                    : item.reason === 'completion_drop'
                      ? '触发完成率条件'
                      : '尚未触发'
                }}
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </section>
</template>
<style scoped>
.note {
  padding: 0 22px 16px;
  line-height: 1.75;
}
@media (max-width: 760px) {
  .table-wrap td[data-label] {
    grid-column: 1/-1;
    display: flex;
    justify-content: space-between;
  }
  td[data-label]::before {
    content: attr(data-label);
    color: var(--gray);
  }
}
</style>
