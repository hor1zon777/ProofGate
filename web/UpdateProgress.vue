<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CircleAlert, CircleCheck, Terminal } from '@lucide/vue'
import LoadingStatus from './LoadingStatus.vue'

type Entry = { at: number; code: string }
const props = defineProps<{ events?: Entry[] | null; kind?: string; result: string; offline: boolean }>()
const labels: Record<string, string> = {
  checking: '正在检查正式版本',
  proxy_forward: '使用正向代理查询 GitHub 标签和下载源码',
  proxy_prefix: '直接查询 GitHub 标签，使用加速前缀下载源码',
  proxy_config_error: '无法读取代理配置，请检查更新服务版本和 GitHub HTTPS 仓库地址',
  proxy_tags_error: '无法获取 GitHub 正式标签，请检查网络与代理设置',
  proxy_fetch_error: '通过代理下载源码失败，请检查代理能否拉取 Git 仓库',
  tag_mismatch: '下载的标签与源仓库不一致，已停止更新',
  validate_point: '核对上版镜像、源码和回滚点',
  schema_check: '比对当前数据库与目标版本的结构',
  schema_error: '结构检查未通过，请检查数据库、目标版本支持和任务状态',
  compat_copy: '将当前停服备份解包到隔离卷',
  compat_verify: '使用旧版程序检查数据完整性、策略、审计链和读写兼容性',
  compat_error: '数据副本检查未通过，已取消程序回滚',
  compatible: '兼容性检查通过，保留当前业务数据',
  point_error: '回滚点校验失败，未切换版本',
  prepare: '恢复上版数据库，保留当前权限和审计记录',
  prepare_error: '数据准备失败，无法应用回滚点',
  rollback_aborted: '手动回滚失败，已恢复回滚前的版本和数据',
  reverted: '手动回滚完成，已通过健康检查',
  current: '已包含最新正式版，无需升级',
  manual: '当前部署需要手动升级',
  available: '已核对正式版本和目标提交',
  building: '正在构建新版镜像',
  npm: '安装前端依赖',
  frontend: '编译控制台和验证组件',
  modules: '下载 Go 依赖',
  backend: '编译服务端程序',
  export: '导出新版镜像',
  built: '新版镜像构建完成',
  stopping: '正在停止旧容器',
  backup: '正在备份数据目录',
  verified: '备份已生成，必需文件检查通过',
  launch: '正在创建新版容器',
  health: '正在检查新版服务和数据库',
  activate: '新版检查通过，正在切换版本',
  complete: '升级完成，已开放服务',
  failed: '任务失败',
  interrupted: '更新任务中断，正在恢复原服务',
  check_error: '获取或核对正式版本失败',
  preflight_error: '容器、数据卷或服务状态检查未通过',
  build_error: '新版镜像构建失败，旧版继续运行',
  backup_error: '停服或备份检查失败，已中止升级',
  launch_error: '创建新版容器失败',
  health_error: '新版健康检查超时',
  activate_error: '切换版本失败，请检查工作区和卷状态',
  resumed: '原容器已恢复运行',
  rollback: '升级失败，正在停止新版容器',
  restore: '正在恢复升级前的数据',
  restart: '正在启动旧版镜像',
  verify_old: '正在检查旧版服务和数据库',
  rolledback: '旧版健康检查通过，回滚完成',
  blocked: '恢复未完成，已暂停后续升级',
}
const time = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const entries = computed(() => (props.events || []).filter((e) => Object.hasOwn(labels, e.code)))
const running = computed(() => ['queued', 'running'].includes(props.result))
const rollback = computed(
  () => props.kind === 'rollback' || entries.value.some((e) => e.code === 'rollback'),
)
const last = computed(() => entries.value.at(-1)?.code)
const stages = computed(() =>
  props.kind === 'rollback'
    ? entries.value.some((e) => e.code === 'schema_check')
      ? ['stopping', 'backup', 'verified', 'compatible', 'restart', 'verify_old', 'reverted']
      : ['stopping', 'backup', 'verified', 'restart', 'verify_old', 'reverted']
    : rollback.value
      ? ['restore', 'restart', 'verify_old', 'rolledback']
      : ['available', 'built', 'backup', 'verified', 'health', 'activate', 'complete'],
)
const completed = computed(
  () => stages.value.filter((code) => entries.value.some((e) => e.code === code)).length,
)
const track = computed(
  () =>
    props.kind !== 'check' &&
    !['current', 'manual', 'changed', 'missed'].includes(props.result) &&
    (completed.value > 0 || rollback.value),
)
const title = computed(() => (rollback.value ? '回滚步骤' : '升级步骤'))
const log = ref<HTMLElement>()
const following = ref(true)
function onScroll() {
  const el = log.value
  if (el) following.value = el.scrollHeight - el.clientHeight - el.scrollTop < 16
}
watch(
  entries,
  () => {
    if (log.value && following.value) log.value.scrollTop = log.value.scrollHeight
  },
  { flush: 'post' },
)
</script>
<template>
  <section v-if="running || entries.length" class="card pad stack">
    <div class="spread wrap">
      <h2 class="row">
        <Terminal />
        执行日志
      </h2>
      <span class="small">北京时间</span>
    </div>
    <div class="stack meter" :class="{ rollback }">
      <div class="spread wrap">
        <div class="row stage" role="status">
          <LoadingStatus v-if="running" aria-label="任务进行中" />
          <CircleAlert
            v-else-if="
              ['failed', 'blocked', 'changed'].includes(result) ||
              (result === 'rolledback' && kind !== 'rollback')
            "
            class="alert"
          />
          <CircleCheck v-else class="ok" />
          {{
            offline && running
              ? '正在重新连接，恢复后补齐日志'
              : last
                ? labels[last]
                : '等待更新服务接收任务'
          }}
        </div>
        <span class="small" v-if="track">{{ title }}已完成 {{ completed }} / {{ stages.length }}</span>
      </div>
      <progress
        v-if="track"
        :aria-label="title"
        :value="completed"
        :max="stages.length"
        :aria-valuetext="'已完成 ' + completed + ' 项，共 ' + stages.length + ' 项'"
      ></progress>
    </div>
    <ol
      v-if="entries.length"
      ref="log"
      role="log"
      aria-label="更新任务日志"
      aria-relevant="additions"
      tabindex="0"
      @scroll="onScroll"
    >
      <li
        v-for="(entry, i) in entries"
        :key="i + '-' + entry.at + entry.code"
        :class="{
          alert: entry.code.endsWith('_error') || ['blocked', 'failed', 'rollback'].includes(entry.code),
          ok: ['rolledback', 'complete', 'resumed', 'reverted'].includes(entry.code),
        }"
      >
        <time :datetime="new Date(entry.at * 1000).toISOString()">{{ time.format(entry.at * 1000) }}</time>
        <span>{{ labels[entry.code] }}</span>
      </li>
    </ol>
  </section>
</template>
<style scoped>
.meter {
  gap: 10px;
}
.stage {
  font-weight: 500;
  font-size: 14px;
  flex-wrap: nowrap;
}
.stage :deep(svg) {
  flex-shrink: 0;
}
progress {
  width: 100%;
  height: 9px;
  accent-color: var(--primary);
  border: none;
  border-radius: 6px;
  background: var(--inset);
  overflow: hidden;
  display: block;
}
progress::-webkit-progress-bar {
  background: var(--inset);
}
progress::-webkit-progress-value {
  background: var(--primary);
  border-radius: 6px;
}
.rollback progress {
  accent-color: var(--amber);
}
.rollback progress::-webkit-progress-value {
  background: var(--amber);
}
ol {
  background: var(--canvas);
  border: 1px solid var(--line);
  border-radius: 10px;
  padding: 12px 16px;
  list-style: none;
  margin: 0;
  max-height: 190px;
  overflow: auto;
  scrollbar-gutter: stable;
  font-size: 13px;
  color: var(--dim);
}
li {
  display: flex;
  align-items: baseline;
  gap: 16px;
  padding: 3px 0;
}
time {
  font:
    12px ui-monospace,
    Consolas,
    monospace;
  color: var(--gray);
}
.ok {
  color: var(--green);
}
.alert {
  color: var(--amber);
}
</style>
