<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorText, type Site } from './app'
type Metrics = {
  sample: number
  reviewed: number
  normal: number
  completed: number
  issued: number
  timeout: number
  rejected: number
}
type Item = { action: string; rollout: number; before: Metrics; after: Metrics }
type Total = Pick<Metrics, 'sample' | 'rejected'>
const forecast = ref<Total>(),
  actual = ref<Total>()
const props = defineProps<{ site: Site }>()
const rows = ref<Item[]>(),
  error = ref('')
const rate = (n: number, d: number) => (d ? ((100 * n) / d).toFixed(1) + '% (' + n + '/' + d + ')' : '—')
onMounted(async () => {
  try {
    const result = await api<{ items: Item[]; version: number; forecast?: Total; actual?: Total }>(
      'sites/' + props.site.id + '/evaluation',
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
  <section class="card">
    <div class="card-head"><h2>发布后实际结果</h2></div>
    <div v-if="forecast && actual" class="note">
      <b>全站追加验证或拒绝占比</b>
      <p>
        发布前 7 天模拟 {{ rate(forecast.rejected, forecast.sample) }} · 当前版本实际
        {{ rate(actual.rejected, actual.sample) }}
      </p>
      <p class="small">含灰度组外流量，按决策即时统计。各取最近 10,000 条可评估记录。</p>
    </div>
    <p class="small note">
      对比近 30 天相同动作和灰度分组。每版最多 10,000
      条，排除硬限制及两倍有效期内的请求。正常完成率按已确认正常样本的业务完成回传统计，超时率按已签发挑战统计。无样本显示
      —。
    </p>
    <p v-if="error" class="notice danger">{{ error }}</p>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>动作 · 分组</th>
            <th>版本</th>
            <th>样本</th>
            <th>复核覆盖率</th>
            <th>正常完成率</th>
            <th>计算超时率</th>
            <th>追加验证或拒绝</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="item in rows" :key="item.action">
            <tr v-for="(m, index) in [item.before, item.after]" :key="index">
              <td>{{ item.action }} · {{ item.rollout }}%</td>
              <td>{{ site.version + index > 1 ? 'v' + (site.version - 1 + index) : '—' }}</td>
              <td data-label="样本">{{ m.sample }}</td>
              <td data-label="复核覆盖率">{{ rate(m.reviewed, m.sample) }}</td>
              <td data-label="正常完成率">{{ rate(m.completed, m.normal) }}</td>
              <td data-label="计算超时率">{{ rate(m.timeout, m.issued) }}</td>
              <td data-label="追加验证或拒绝">{{ m.rejected }}</td>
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
