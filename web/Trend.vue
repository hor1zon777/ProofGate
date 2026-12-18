<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { init, use, graphic, type ECharts } from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { time } from './app'
use([LineChart, GridComponent, TooltipComponent, CanvasRenderer])
export type Point = { at: number; issued: number; verified: number; denied: number; solved: number }
const props = defineProps<{ points: Point[]; hours: number }>()
const lines = [
  { key: 'issued', color: '#0a6cff', label: '挑战签发' },
  { key: 'verified', color: '#14b8a6', label: '复验通过' },
  { key: 'denied', color: '#f59e0b', label: '请求拒绝' },
] as const
const muted = ref<string[]>([])
const canvas = ref<HTMLElement>()
const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)')
const colorScheme = matchMedia('(prefers-color-scheme: dark)')
let chart: ECharts | undefined, resize: ResizeObserver
function draw() {
  if (!chart) return
  const style = getComputedStyle(canvas.value!)
  const mutedText = style.getPropertyValue('--gray').trim()
  const line = style.getPropertyValue('--line').trim()
  const axis = props.points.map((p) => time(p.at, true))
  const displayed = lines.filter((l) => !muted.value.includes(l.key))
  chart.setOption(
    {
      animation: !reducedMotion.matches,
      animationDuration: 300,
      animationDurationUpdate: 180,
      animationEasingUpdate: 'cubicOut',
      grid: { top: 12, bottom: 30, left: 36, right: 18 },
      tooltip: {
        transitionDuration: reducedMotion.matches ? 0 : 0.12,
        trigger: 'axis',
        confine: true,
        backgroundColor: '#0f172a',
        borderWidth: 0,
        textStyle: { color: '#fff', fontSize: 12 },
        padding: [10, 14],
        axisPointer: { lineStyle: { type: 'dashed', color: '#94a3b8' } },
        valueFormatter: (n: number) => n + ' 次',
      },
      xAxis: {
        type: 'category',
        data: axis,
        boundaryGap: false,
        axisTick: { show: false },
        axisLine: { show: false },
        axisLabel: {
          color: mutedText,
          fontSize: 11,
          margin: 14,
          hideOverlap: true,
          interval: Math.max(1, Math.ceil(axis.length / (chart.getWidth() < 450 ? 4 : 7)) - 1),
          formatter: (t: string) =>
            props.hours === 0
              ? t.slice(-8)
              : props.hours === 24
                ? t.slice(6, 11)
                : props.hours === 168
                  ? t.slice(0, 8) + '时'
                  : t.slice(0, 5),
        },
      },
      yAxis: {
        type: 'value',
        minInterval: 1,
        splitNumber: 4,
        axisLabel: {
          color: mutedText,
          fontSize: 11,
          formatter: (v: number) => (v >= 1000 ? v / 1000 + 'k' : String(v)),
        },
        splitLine: { lineStyle: { color: line, type: 'dashed' } },
      },
      series: displayed.map((s) => ({
        id: s.key,
        name: s.label,
        type: 'line',
        smooth: 0.15,
        data: props.points.map((p) => p[s.key]),
        symbol: 'circle',
        symbolSize: 7,
        showSymbol: false,
        lineStyle: { color: s.color, width: 2.5 },
        itemStyle: { color: s.color },
        areaStyle:
          s.key === 'issued'
            ? {
                color: new graphic.LinearGradient(0, 0, 0, 1, [
                  { offset: 0, color: '#0a6cff28' },
                  { offset: 1, color: '#0a6cff03' },
                ]),
              }
            : undefined,
      })),
    },
    { replaceMerge: ['series'] },
  )
}
function toggle(k: string) {
  if (muted.value.includes(k)) muted.value = muted.value.filter((v) => v !== k)
  else if (muted.value.length < 2) muted.value.push(k)
  draw()
}
onMounted(() => {
  reducedMotion.addEventListener('change', draw)
  colorScheme.addEventListener('change', draw)
  chart = init(canvas.value!)
  resize = new ResizeObserver(() => {
    chart?.resize()
    draw()
  })
  resize.observe(canvas.value!)
  draw()
})
watch(() => props.points, draw)
onBeforeUnmount(() => {
  reducedMotion.removeEventListener('change', draw)
  colorScheme.removeEventListener('change', draw)
  resize?.disconnect()
  chart?.dispose()
  chart = undefined
})
</script>
<template>
  <section class="card trend">
    <div class="card-head">
      <h2>{{ hours === 0 ? '每秒验证事件' : '验证趋势' }}</h2>
      <div class="row legend">
        <button
          v-for="l in lines"
          :key="l.key"
          :class="{ off: muted.includes(l.key) }"
          :aria-pressed="!muted.includes(l.key)"
          @click="toggle(l.key)"
        >
          <span :style="{ background: l.color }" />
          {{ l.label }}
        </button>
      </div>
    </div>
    <div class="plot">
      <div class="canvas" ref="canvas" role="img" aria-label="挑战签发、复验通过和拒绝的趋势折线图"></div>
      <div class="plot-message" v-if="!points.some((p) => p.issued || p.verified || p.denied)">
        当前时段暂无流量
      </div>
    </div>
  </section>
</template>
<style scoped>
.trend {
  display: flex;
  flex-direction: column;
}
.legend {
  gap: 16px;
}
.legend button {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--gray);
  font-size: 12px;
  transition: opacity var(--fast);
}
.legend button.off {
  opacity: 0.4;
}
.legend button span {
  width: 8px;
  height: 8px;
  border-radius: 50%;
}
.plot {
  position: relative;
  flex: 1;
  margin: 8px 16px 24px;
  min-height: 230px;
}
.canvas {
  position: absolute;
  inset: 0;
}
.plot-message {
  position: absolute;
  pointer-events: none;
  top: 45%;
  left: 50%;
  transform: translate(-50%, -50%);
  padding: 5px 11px;
  color: var(--gray);
  background: var(--surface);
  border-radius: 6px;
  font-size: 13px;
}
@media (max-width: 600px) {
  .plot {
    min-height: 195px;
    margin-inline: 8px;
  }
  .legend {
    gap: 10px;
  }
}
</style>
