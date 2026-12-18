<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { History, ChevronLeft, ChevronRight, Undo2, ArrowRight } from '@lucide/vue'
import { api, errorText } from './app'
import LoadingStatus from './LoadingStatus.vue'
import Modal from './Modal.vue'
import UpdateProgress from './UpdateProgress.vue'
type RecordItem = {
  id: string
  kind: string
  mode?: string
  before: string
  after: string
  target: string
  revision?: string
  started: number
  finished: number
  snapshot?: number
  result: string
  events: { at: number; code: string }[] | null
}
type List = { items: RecordItem[]; page: number; total: number }
const props = defineProps<{ previous?: string; disabled: boolean; result: string }>()
defineEmits<{ rollback: [] }>()
const data = ref<List>(),
  selected = ref<RecordItem>(),
  error = ref(''),
  loading = ref(false)
const pages = computed(() => Math.ceil((data.value?.total || 0) / 10))
const timestamp = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const date = (at: number) => timestamp.format(at * 1000)
function duration(item: RecordItem) {
  const seconds = Math.max(0, item.finished - item.started)
  return seconds < 1
    ? '不足 1 秒'
    : (seconds >= 3600 ? Math.floor(seconds / 3600) + ' 小时 ' : '') +
        (seconds >= 60 ? Math.floor((seconds % 3600) / 60) + ' 分 ' : '') +
        (seconds % 60) +
        ' 秒'
}
const kinds: Record<string, string> = { auto: '定时升级', upgrade: '手动升级', rollback: '手动回滚' }
function operation(item: RecordItem) {
  return item.kind === 'rollback'
    ? item.mode === 'program'
      ? '仅回滚程序'
      : '回滚并恢复备份'
    : kinds[item.kind]
}
function result(row: RecordItem) {
  if (row.result === 'rolledback') return row.kind === 'rollback' ? '回滚成功' : '已自动回滚'
  if (row.result === 'updated') return '升级成功'
  if (row.result === 'blocked') return '需人工处理'
  if (row.result === 'changed') return '目标已变化'
  return row.kind === 'rollback' ? '回滚失败' : '升级失败'
}
let request = 0
async function load(page = 1) {
  const id = ++request
  loading.value = true
  error.value = ''
  try {
    const res = await api<List>('updates/history?page=' + page)
    if (id === request) data.value = res
  } catch (e) {
    if (id === request) error.value = errorText(e)
  } finally {
    if (id === request) loading.value = false
  }
}
onMounted(() => load())
watch(
  () => props.result,
  () => {
    if (!['queued', 'running'].includes(props.result)) void load()
  },
)
</script>
<template>
  <section class="card pad stack" :aria-busy="loading">
    <div class="spread wrap">
      <h2 class="row">
        <History />
        升级历史
      </h2>
      <span class="small" v-if="data">共 {{ data.total }} 条 · 北京时间</span>
    </div>
    <div v-if="error" class="notice danger">
      {{ error }}
      <button class="link" @click="load()">重试</button>
    </div>
    <LoadingStatus v-if="loading && !data" class="empty">正在读取升级历史</LoadingStatus>
    <template v-if="data">
      <p v-if="!data.items.length" class="empty">暂无升级记录。仅检查版本不会生成升级记录。</p>
      <div class="records" v-else>
        <div class="line headings" aria-hidden="true">
          <span>开始时间</span>
          <span>操作</span>
          <span>升级前 → 完成后</span>
          <span>耗时</span>
          <span>结果</span>
          <span>操作详情</span>
        </div>
        <article v-for="item in data.items" :key="item.id" class="line">
          <span class="date">{{ date(item.started) }}</span>
          <span>{{ operation(item) }}</span>
          <div class="row versions">
            {{ item.before || '未知' }}
            <ArrowRight aria-label="至" />
            {{ item.after || '未确认' }}
          </div>
          <span class="elapsed">{{ duration(item) }}</span>
          <span>
            <span
              class="outcome"
              :class="{
                success:
                  item.result === 'updated' || (item.kind === 'rollback' && item.result === 'rolledback'),
                warning: item.result === 'rolledback' && item.kind !== 'rollback',
              }"
            >
              {{ result(item) }}
            </span>
          </span>
          <div class="row wrap">
            <button class="link" @click="selected = item">详细日志</button>
            <button
              v-if="item.id === previous"
              class="link"
              @click="$emit('rollback')"
              :disabled="disabled"
            >
              <Undo2 />
              一键回滚
            </button>
          </div>
        </article>
      </div>
      <div v-if="pages > 1" class="form-actions">
        <button
          class="icon-btn"
          aria-label="上一页"
          :disabled="loading || data.page <= 1"
          @click="load(data.page - 1)"
        >
          <ChevronLeft />
        </button>
        {{ data.page }} / {{ pages }}
        <button
          class="icon-btn"
          aria-label="下一页"
          :disabled="loading || data.page >= pages"
          @click="load(data.page + 1)"
        >
          <ChevronRight />
        </button>
      </div>
    </template>
  </section>
  <Modal v-if="selected" title="升级详情" large @close="selected = undefined">
    <div class="stack">
      <div class="spread wrap">
        <b class="row versions">
          {{ selected.before || '未知' }}
          <ArrowRight aria-label="至" />
          {{ selected.after || '未确认' }}
        </b>
        {{ operation(selected) }} · {{ result(selected) }}
      </div>
      <div class="facts">
        <div>
          <small>开始时间</small>
          {{ date(selected.started) }}
        </div>
        <div>
          <small>结束时间</small>
          {{ date(selected.finished) }}
        </div>
        <div>
          <small>耗时</small>
          {{ duration(selected) }}
        </div>
        <div>
          <small>目标版本</small>
          {{ selected.target || '未知' }} {{ selected.revision?.slice(0, 8) }}
        </div>
        <div>
          <small>任务编号</small>
          {{ selected.id }}
        </div>
        <div v-if="selected.snapshot">
          <small>停服备份时间</small>
          {{ date(selected.snapshot) }}
        </div>
      </div>
      <UpdateProgress
        v-if="selected.events?.length"
        :events="selected.events"
        :kind="selected.kind"
        :result="selected.result"
        :offline="false"
      />
      <p v-else class="small">此任务没有可用的执行日志。</p>
    </div>
  </Modal>
</template>
<style scoped>
.line {
  display: grid;
  grid-template-columns: 1.35fr 0.73fr 1.25fr 0.85fr 0.94fr 1.2fr;
  align-items: center;
  gap: 12px;
  padding: 17px 10px;
  border-bottom: 1px solid var(--line);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.headings {
  background: var(--canvas);
  color: var(--gray);
  padding-block: 12px;
}
.versions {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.versions svg {
  color: var(--gray);
  width: 15px;
}
.outcome {
  display: inline-block;
  padding: 3px 8px;
  border-radius: 6px;
  font-size: 12px;
  background: var(--bad-bg);
  color: var(--bad);
}
.success {
  color: var(--green);
  background: var(--good-bg);
}
.warning {
  color: var(--amber);
  background: var(--warn-bg);
}
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(166px, 1fr));
  gap: 16px;
}
.facts small {
  display: block;
  color: var(--gray);
  margin-bottom: 4px;
}
@media (max-width: 1150px) {
  .headings {
    display: none;
  }
  article.line {
    grid-template-columns: 1fr auto;
    padding-inline: 0;
  }
  .line > :nth-child(even) {
    justify-self: end;
  }
  .line > :last-child {
    grid-column: 1/-1;
  }
  .elapsed:before {
    content: '耗时 ';
    color: var(--gray);
  }
}
</style>
