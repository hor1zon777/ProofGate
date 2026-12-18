<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import AdminSelect from './AdminSelect.vue'
import { ref, onMounted } from 'vue'
import { api, errorText, reasons, type Site, type Policy } from './app'
import Modal from './Modal.vue'
const props = defineProps<{ site: Site; scope: string; draft: Policy }>()
defineEmits<{ close: [] }>()
type Simulation = {
  reviewed: number
  unsimulated: string[]
  sample: number
  changed: number
  hard: number
  normal: number
  affected: number
  abuse: number
  caught: number
  before: Record<string, number>
  after: Record<string, number>
  hits: Record<string, number>
  observed: Record<string, number>
}
const sim = ref<Simulation>(),
  days = ref(7),
  pending = ref(false),
  error = ref('')
const effects = { allow: '常规', boost: '提高难度', step_up: '追加验证', deny: '拒绝' }
async function simulate() {
  pending.value = true
  error.value = ''
  sim.value = undefined
  try {
    sim.value = await api<Simulation>('sites/' + props.site.id + '/simulate', {
      days: days.value,
      action: props.scope,
      policy: props.draft,
    })
  } catch (e) {
    error.value = errorText(e)
  } finally {
    pending.value = false
  }
}
onMounted(simulate)
</script>
<template>
  <Modal title="历史模拟" large @close="$emit('close')">
    <div class="stack" :aria-busy="pending">
      <div class="spread wrap">
        <b>{{ site.name }} · {{ scope || '全部动作' }}</b>
        <AdminSelect v-model.number="days" aria-label="模拟时段" :disabled="pending" @change="simulate">
          <option v-for="n in [1, 7, 30]" :key="n" :value="n">最近 {{ n }} 天</option>
        </AdminSelect>
      </div>
      <div class="notice">
        根据历史风险信号回放草稿规则与灰度比例，最多 10,000
        条。不会重新计算硬配额、流量变化或用户反应。观察规则不改变处置。
      </div>
      <LoadingStatus v-if="pending">正在回放历史决策</LoadingStatus>
      <div v-if="error" class="notice danger">{{ error }}</div>
      <template v-if="sim">
        <div class="spread wrap">
          <strong>{{ sim.sample }} 条可模拟 · {{ sim.changed }} 条处置变化</strong>
          <span class="small muted">排除硬限制 {{ sim.hard }} 条</span>
        </div>
        <div class="small">
          复核覆盖率 {{ sim.sample ? ((100 * sim.reviewed) / sim.sample).toFixed(1) + '%' : '—' }} · 已复核
          {{ sim.reviewed }} 条
        </div>
        <div class="small">未模拟 · {{ sim.unsimulated.join('、') }}</div>
        <table>
          <thead>
            <tr>
              <th>处置</th>
              <th>历史实际处置</th>
              <th>草稿预计处置</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(label, k) in effects" :key="k">
              <td>{{ label }}</td>
              <td>{{ sim.before[k] || 0 }}</td>
              <td>{{ sim.after[k] || 0 }}</td>
            </tr>
          </tbody>
        </table>
        <div class="info-block">
          预计会被拒绝或需要追加验证的样本
          <br />
          已确认正常 {{ sim.normal ? sim.affected + ' / ' + sim.normal : '暂无复核数据' }}　 已确认滥用
          {{ sim.abuse ? sim.caught + ' / ' + sim.abuse : '暂无复核数据' }}
        </div>
        <div class="form-grid">
          <div v-for="(label, type) in { hits: '执行命中', observed: '观察命中' }" :key="type">
            <h3>{{ label }}</h3>
            <p v-if="!Object.keys(sim[type]).length">暂无命中</p>
            <div class="spread" v-for="(n, k) in sim[type]" :key="k">
              {{ reasons[k] || k }}
              <b>{{ n }} 次</b>
            </div>
          </div>
        </div>
      </template>
    </div>
  </Modal>
</template>
