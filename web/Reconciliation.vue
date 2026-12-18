<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import { ref, watch } from 'vue'
import { api, siteLabel, errorText, time } from './app'
const props = defineProps<{ site: string; action: string; hours: number }>()
type Day = {
  day: string
  site: string
  action: string
  issued: number
  settled: number
  missing: number
  compute: number | null
  sms: number | null
  other: number | null
}
type Entry = { event: string; previous: string; at: number; compute: number; sms: number; other: number }
type Operation = { action: string; version: number; created: number; history: Entry[] }
const operation = ref(''),
  date = ref(''),
  error = ref(''),
  loading = ref(false),
  detail = ref<Operation>(),
  rows = ref<Day[]>([]),
  truncated = ref(false)
const money = (x: number | null) =>
  x === null ? '—' : '¥' + (x / 1e6).toLocaleString('zh-CN', { maximumFractionDigits: 6 })
let seq = 0
async function load(exact = false) {
  const n = ++seq
  loading.value = true
  error.value = ''
  detail.value = undefined
  try {
    if (exact) {
      const item = await api<Operation>('reconciliation', { site: props.site, operation: operation.value })
      if (seq === n) detail.value = item
    } else {
      rows.value = []
      truncated.value = false
      const result = await api<{ items: Day[]; truncated: boolean }>('reconciliation', {
        site: props.site,
        action: props.action,
        hours: props.hours,
        date: date.value,
      })
      if (seq === n) {
        rows.value = result.items
        truncated.value = result.truncated
      }
    }
  } catch (e) {
    if (seq === n) error.value = errorText(e)
  } finally {
    if (seq === n) loading.value = false
  }
}
watch(
  () => [props.site, props.action, props.hours, date.value],
  () => {
    operation.value = ''
    void load()
  },
  { immediate: true },
)
</script>
<template>
  <section class="card pad stack">
    <div class="spread wrap">
      <h2>费用对账</h2>
      <label class="field">
        签发日期（UTC）
        <input type="date" v-model="date" />
      </label>
    </div>
    <p class="small">
      汇总按所选周期、站点、动作及日期统计，包含各策略版本。未结算表示未收到费用回传。补报或冲正由授权业务服务器提交。
    </p>
    <form class="tools" @submit.prevent="load(true)">
      <input
        v-model.trim="operation"
        aria-label="匿名操作编号"
        :disabled="!site || loading"
        :placeholder="site ? '完整匿名操作编号' : '先选择一个站点'"
        required
        minlength="16"
        maxlength="96"
        @input="detail = undefined"
      />
      <button class="btn" :disabled="!site || loading">查询单笔</button>
      <button class="link" type="button" @click="load()" :disabled="loading">刷新汇总</button>
    </form>
    <p class="small">单笔查询仅按站点和操作编号检索保留期内的记录。冲正后以最后一笔为准。</p>
    <div v-if="error" class="notice danger">{{ error }}</div>
    <div v-if="detail" class="info-block">
      <b>{{ detail.action }} · v{{ detail.version }} · {{ time(detail.created) }}</b>
      <p v-if="!detail.history.length">未结算，等待原单</p>
      <div v-for="v in detail.history" :key="v.event" class="revision">
        <p>{{ v.previous ? '冲正' : '原单' }} · {{ time(v.at) }} · 事件 {{ v.event }}</p>
        <p v-if="v.previous">关联前序 {{ v.previous }}</p>
        <p>计算 {{ money(v.compute) }} · 短信 {{ money(v.sms) }} · 其他 {{ money(v.other) }}</p>
      </div>
    </div>
  </section>
  <section class="card report-card" :aria-busy="loading">
    <div class="card-head"><h2>每日结算明细</h2></div>
    <LoadingStatus v-if="loading" class="empty">正在查询结算明细</LoadingStatus>
    <div v-else-if="!rows.length" class="empty">没有匹配的签发记录</div>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>日期 · 站点 / 动作</th>
            <th>未结算</th>
            <th>已结算 / 签发</th>
            <th>覆盖率</th>
            <th>计算</th>
            <th>短信</th>
            <th>其他</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in rows" :key="d.day + d.site + d.action">
            <td>
              {{ d.day }}
              <small>{{ siteLabel(d.site) }} · {{ d.action }}</small>
            </td>
            <td data-title="未结算">
              <span :class="['pill', d.missing ? 'warn' : 'good']">{{ d.missing }} 笔</span>
            </td>
            <td data-title="已结算 / 签发">{{ d.settled }} / {{ d.issued }}</td>
            <td data-title="覆盖率">{{ ((100 * d.settled) / d.issued).toFixed(1) }}%</td>
            <td data-title="计算">{{ money(d.compute) }}</td>
            <td data-title="短信">{{ money(d.sms) }}</td>
            <td data-title="其他">{{ money(d.other) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="truncated" class="notice">仅显示前 500 组，请缩小日期或动作范围。</p>
  </section>
</template>
<style scoped>
.revision {
  overflow-wrap: anywhere;
  margin-top: 12px;
}
form input {
  max-width: 390px;
}
</style>
