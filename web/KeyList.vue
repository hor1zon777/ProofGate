<script setup lang="ts">
import LoadingStatus from './LoadingStatus.vue'
import { ref, watch } from 'vue'
import { api, errorText, time } from './app'
const props = defineProps<{ site?: string }>()
type Entry = {
  backups?: number
  purpose: string
  version: number
  starts: number
  expires: number
  permissions: string
  uses: number
  last_used: number
  status: string
  revoked: number
}
const keys = ref<Entry[]>(),
  error = ref('')
const labels: Record<string, string> = {
  challenge: '挑战签名',
  verify: '票据核销',
  field: '字段加密',
  archive: '备份加密',
  audit: '审计签名',
  service: '站点凭据',
}
const status: Record<string, string> = {
  active: '生效中',
  scheduled: '待生效',
  expired: '已到期',
  revoked: '已撤销',
}
watch(
  () => props.site,
  async (id) => {
    keys.value = undefined
    error.value = ''
    try {
      keys.value = await api<Entry[]>('keys?site=' + encodeURIComponent(id || ''))
    } catch (e) {
      error.value = errorText(e)
    }
  },
  { immediate: true },
)
</script>
<template>
  <div v-if="error" class="notice danger">{{ error }}</div>
  <div v-else-if="!keys" aria-busy="true"><LoadingStatus>正在读取密钥记录</LoadingStatus></div>
  <div v-else-if="!keys.length" class="notice">暂无密钥记录</div>
  <div class="table-wrap" v-else>
    <table>
      <thead>
        <tr>
          <th>用途与版本</th>
          <th>状态</th>
          <th>生效时间</th>
          <th>到期或撤销时间</th>
          <th>使用次数 / 最近使用</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="k in keys" :key="k.purpose + k.version">
          <td>
            <b>{{ labels[k.purpose] }} v{{ k.version }}</b>
            <small>{{ k.permissions }}</small>
            <small v-if="k.backups !== undefined">本机保留 {{ k.backups }} 份备份</small>
          </td>
          <td>
            <span
              :class="['pill', k.status === 'active' ? 'good' : k.status === 'scheduled' ? 'warn' : '']"
            >
              {{ status[k.status] }}
            </span>
          </td>
          <td data-label="生效">{{ time(k.starts) }}</td>
          <td data-label="结束">{{ time(k.revoked || k.expires) }}</td>
          <td data-label="使用">
            {{ k.uses }} 次
            <small>{{ time(k.last_used) }}</small>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
<style scoped>
@media (max-width: 760px) {
  .table-wrap tbody tr {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .table-wrap td[data-label] {
    grid-column: 1/-1;
    display: flex;
    gap: 8px;
    align-items: center;
  }
  td[data-label]::before {
    content: attr(data-label);
    color: var(--gray);
    margin-right: auto;
  }
}
</style>
