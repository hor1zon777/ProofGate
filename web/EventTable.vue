<script setup lang="ts">
import type { Entry } from './app'
import { time, stages, reasons, siteLabel } from './app'
import { Activity } from '@lucide/vue'
defineProps<{ rows: Entry[]; mini?: boolean }>()
</script>
<template>
  <div v-if="!rows.length" class="empty">
    <Activity />
    <b>还没有验证记录</b>
    <p>调整筛选条件，或在接入页面完成一次验证。</p>
    <slot name="empty-action" />
  </div>
  <div v-else class="table-wrap event-grid">
    <table>
      <thead>
        <tr>
          <th>时间</th>
          <th>站点</th>
          <th>业务动作</th>
          <th>验证阶段</th>
          <th v-if="!mini">挑战 ID</th>
          <th>规则</th>
          <th v-if="!mini">版本</th>
          <th v-if="!mini">设备</th>
          <th>耗时</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="item in rows" :key="item.id">
          <td class="mono e-time">{{ time(item.at, true) }}</td>
          <td class="e-name">{{ siteLabel(item.site) }}</td>
          <td class="mono e-action">{{ item.action }}</td>
          <td class="e-status">
            <span
              class="pill"
              :class="
                item.stage === 'denied' || item.stage === 'abuse'
                  ? 'danger'
                  : item.stage === 'issued'
                    ? 'blue'
                    : 'good'
              "
            >
              <span class="dot" />
              {{ stages[item.stage] || item.stage }}
            </span>
          </td>
          <td v-if="!mini" class="mono e-flow">{{ item.flow || '—' }}</td>
          <td class="e-reason">{{ reasons[item.reason] || item.reason }}</td>
          <td v-if="!mini" class="e-version">v{{ item.version }}</td>
          <td v-if="!mini" class="e-device">
            {{ item.device === 'desktop' ? '桌面' : item.device === 'mobile' ? '移动' : '—' }}
          </td>
          <td class="mono e-latency">
            {{ item.ms ? item.ms + ' ms' : ['solved', 'verified'].includes(item.stage) ? '< 1 ms' : '—' }}
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
