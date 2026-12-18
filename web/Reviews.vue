<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import { ref, watch } from 'vue'
import { ListChecks, RefreshCw } from '@lucide/vue'
import { api, time, canEdit, reasons, errorText, notify, type Site } from './app'
import Modal from './Modal.vue'
const dialog = ref<InstanceType<typeof Modal>>()

type Row = {
  id: string
  at: number
  action: string
  version: number
  rule: string
  effect: string
  observations: string
  features: string
  review: string
  verdict: string
  reviewer: string
}
const props = defineProps<{ site: Site }>()
const effects: Record<string, string> = {
  allow: '常规',
  boost: '加难',
  step_up: '追加验证',
  deny: '拒绝',
  hard: '硬性限制',
}
const verdicts: Record<string, string> = { legitimate: '正常', abuse: '滥用' }
const rows = ref<Row[]>([]),
  detail = ref<Row>(),
  effect = ref(''),
  action = ref(''),
  flow = ref(''),
  error = ref(''),
  pending = ref(false)
const loading = ref(false)
let seq = 0
async function load() {
  const n = ++seq
  loading.value = true
  error.value = ''
  const q = new URLSearchParams({ action: action.value, effect: effect.value, flow: flow.value })
  try {
    const items = await api<Row[]>('sites/' + props.site.id + '/decisions?' + q)
    if (n === seq) rows.value = items
  } catch (e) {
    if (n === seq) error.value = errorText(e)
  } finally {
    if (n === seq) loading.value = false
  }
}
watch([action, effect], load, { immediate: true })
async function review(label: string) {
  const d = detail.value
  if (!d) return
  pending.value = true
  try {
    await api('sites/' + props.site.id + '/decisions/' + d.id + '/review', { label, previous: d.review })
    await dialog.value?.close()
    notify('复核记录已更新')
    await load()
  } catch (e) {
    error.value = errorText(e)
  } finally {
    pending.value = false
  }
}
const labels: Record<string, string> = {
  cost: '业务成本分',
  frequency: '最高额度使用率 %',
  historyPoints: '历史加减分',
  legitimate: '确认正常',
  ip: 'IP 使用率 %',
  session: '会话使用率 %',
  subject: '业务对象使用率 %',
  score: '综合风险分',
  group: '灰度分组',
  rollout: '生效比例 %',
  abuse: '确认滥用',
  recent: '近期异常',
}
</script>
<template>
  <section class="card" :aria-busy="loading">
    <div class="card-head">
      <h2>决策复核</h2>
      <span class="small muted">最近 30 天内最新 100 条匹配记录</span>
    </div>
    <div class="tools filters">
      <AdminSelect v-model="action" aria-label="筛选动作">
        <option value="">全部动作</option>
        <option v-for="a in site.actions" :key="a">{{ a }}</option>
      </AdminSelect>
      <AdminSelect v-model="effect" aria-label="筛选决策">
        <option value="">全部决策</option>
        <option v-for="(v, k) in effects" :key="k" :value="k">{{ v }}</option>
      </AdminSelect>
      <input v-model.trim="flow" placeholder="按完整挑战 ID 查询" @keyup.enter="load" />
      <button class="btn" @click="load">
        <RefreshCw />
        查询
      </button>
    </div>
    <div v-if="error" class="notice danger">{{ error }}</div>
    <LoadingStatus v-else-if="loading" class="empty">正在读取决策记录</LoadingStatus>
    <div v-else-if="!rows.length" class="empty">
      <ListChecks />
      暂无匹配的决策记录
    </div>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间与动作</th>
            <th>实际处置</th>
            <th>命中规则</th>
            <th>人工 / 业务结论</th>
            <th>详情</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in rows" :key="d.id">
            <td>
              {{ time(d.at, true) }}
              <small>{{ d.action }} · v{{ d.version }}</small>
            </td>
            <td>
              <span
                class="pill"
                :class="d.effect === 'allow' ? 'good' : d.effect === 'boost' ? 'warn' : 'danger'"
              >
                {{ effects[d.effect] }}
              </span>
            </td>
            <td>
              {{ reasons[d.rule] || d.rule }}
              <small v-if="d.observations !== '[]'">
                观察 · {{ JSON.parse(d.observations).join('、') }}
              </small>
            </td>
            <td>{{ verdicts[d.review] || '—' }} / {{ verdicts[d.verdict] || '—' }}</td>
            <td>
              <button class="link" @click="detail = d">{{ canEdit ? '复核' : '查看' }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
  <Modal ref="dialog" v-if="detail" title="决策详情" :busy="pending" @close="detail = undefined">
    <div class="stack">
      <dl class="details">
        <dt>挑战</dt>
        <dd class="mono">{{ detail.id }}</dd>
        <dt>策略版本</dt>
        <dd>v{{ detail.version }} · {{ detail.action }}</dd>
        <dt>处置</dt>
        <dd>{{ effects[detail.effect] }} · {{ reasons[detail.rule] || detail.rule }}</dd>
        <template v-for="(v, k) in labels" :key="k">
          <dt>{{ v }}</dt>
          <dd>{{ JSON.parse(detail.features)[k] ?? '未知' }}</dd>
        </template>
        <dt>业务反馈</dt>
        <dd>{{ verdicts[detail.verdict] || '暂无' }}</dd>
        <dt>人工结论</dt>
        <dd>{{ verdicts[detail.review] || '未复核' }} {{ detail.reviewer }}</dd>
      </dl>
      <p class="notice">人工复核用于风险分析与模拟，优先于业务反馈。不会重放或撤销已经发生的业务操作。</p>
      <div class="notice danger" v-if="error">{{ error }}</div>
      <div class="form-actions" v-if="canEdit">
        <button class="btn" v-if="detail.review" @click="review('')" :disabled="pending">撤回复核</button>
        <button class="btn danger" @click="review('abuse')" :disabled="pending">确认滥用</button>
        <button class="btn primary" @click="review('legitimate')" :disabled="pending">标记正常</button>
      </div>
    </div>
  </Modal>
</template>
<style scoped>
.filters {
  padding: 0 22px 18px;
}
.filters input {
  max-width: 230px !important;
}
td {
  white-space: normal;
  overflow-wrap: anywhere;
}
</style>
