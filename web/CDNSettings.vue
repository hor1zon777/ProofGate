<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Network, RefreshCw } from '@lucide/vue'
import { api, errorText } from './app'
import { ipHeaders, type CDNConfig, type CDNStatus, type IPPreview } from './cdn'

const props = defineProps<{ status: CDNStatus; changed: boolean; busy: boolean }>()
const form = defineModel<CDNConfig>({ required: true })
const emit = defineEmits<{ save: [ip: string] }>()
const preview = ref<IPPreview>()
const failure = ref('')
const refresh = ref(0)
const custom = ref(false)
const extra = ref('')
const header = computed({
  get: () => (custom.value ? 'custom' : form.value.ipHeader || 'X-Real-IP'),
  set(value: string) {
    custom.value = value === 'custom'
    form.value.ipHeader = custom.value ? extra.value : value
  },
})
watch(
  () => form.value,
  (v) => {
    custom.value = !!v.ipHeader && !ipHeaders.includes(v.ipHeader)
    extra.value = custom.value ? v.ipHeader : ''
  },
  { immediate: true },
)
watch(
  () => [form.value, custom.value, refresh.value, props.status],
  (_, __, cleanup) => {
    preview.value = undefined
    failure.value = ''
    if (form.value.enabled && custom.value && !form.value.ipHeader) {
      failure.value = '请填写自定义请求头名称。'
      return
    }
    if (!props.changed && !refresh.value) {
      preview.value = props.status.current
      return
    }
    let active = true
    const timer = window.setTimeout(async () => {
      try {
        const check = await api<IPPreview>('security/cdn/preview', form.value)
        if (active) preview.value = check
      } catch (e) {
        if (active) failure.value = errorText(e)
      }
    }, 250)
    cleanup(() => {
      active = false
      clearTimeout(timer)
    })
  },
  { deep: true, immediate: true },
)
const problem = computed(() => failure.value || preview.value?.problem)
const result = computed(() => {
  if (!form.value.enabled) return '已关闭，使用连接 IP'
  if (!preview.value?.trusted) return '连接来源不在可信列表，忽略转发头'
  return preview.value.forwarded ? '来自可信代理，使用透传 IP' : '未收到透传 IP，使用连接 IP'
})
</script>

<template>
  <section class="card pad stack cdn" aria-labelledby="cdn-title">
    <div class="spread wrap">
      <h2 id="cdn-title" class="row">
        <Network />
        CDN 与真实 IP
      </h2>
      <label class="row">
        启用 IP 透传
        <input type="checkbox" role="switch" class="switch" v-model="form.enabled" :disabled="busy" />
      </label>
    </div>
    <p>
      登录记录、请求限流和管理端网段限制使用识别后的
      IP。请只信任实际回源的代理，确保代理覆盖客户端传入的同名请求头。
    </p>
    <p v-if="status.override" class="notice warn">
      启动参数指定了代理或请求头。保存立即生效，重启时启动参数会覆盖对应字段。
    </p>
    <template v-if="form.enabled">
      <label class="field">
        可信代理 IP 或 CIDR 网段
        <textarea
          v-model.trim="form.proxy"
          rows="3"
          :disabled="busy"
          maxlength="16384"
          placeholder="例如 127.0.0.1 或 192.0.2.0/24，多个地址用逗号或换行分隔"
        ></textarea>
      </label>
      <fieldset class="stack headers" :disabled="busy">
        <legend>客户端 IP 请求头</legend>
        <div class="choices">
          <label v-for="item in ipHeaders" :key="item" class="check-line">
            <input type="radio" name="cdn-header" :value="item" v-model="header" />
            {{ item }}
          </label>
          <label class="check-line">
            <input type="radio" name="cdn-header" value="custom" v-model="header" />
            自定义
          </label>
        </div>
        <label v-if="custom" class="field">
          自定义请求头名称
          <input
            type="text"
            autocomplete="off"
            maxlength="64"
            placeholder="例如 X-Visitor-IP"
            v-model.trim="form.ipHeader"
            @input="extra = ($event.target as HTMLInputElement).value.trim()"
          />
        </label>
        <p v-if="header === 'X-Forwarded-For'">
          从右向左跳过可信代理，取第一个非代理地址。请列出链路中所有可信节点。
        </p>
      </fieldset>
    </template>
    <p v-else-if="form.proxy">关闭后使用连接 IP，保留可信代理列表以识别 HTTPS 转发。</p>
    <div class="preview stack">
      <div class="spread wrap">
        <b>{{ changed ? '保存后预览' : '当前请求' }}</b>
        <button type="button" class="link" @click="refresh++" :disabled="busy">
          <RefreshCw />
          重新识别
        </button>
      </div>
      <dl>
        <div>
          <dt>连接 IP</dt>
          <dd>{{ preview?.peer || status.current.peer }}</dd>
        </div>
        <div>
          <dt>透传 IP</dt>
          <dd>{{ preview?.forwarded || '—' }}</dd>
        </div>
        <div>
          <dt>识别结果</dt>
          <dd>{{ problem ? '无法应用' : preview?.effective || '识别中…' }}</dd>
        </div>
      </dl>
      <p aria-live="polite" :class="{ 'notice danger': problem }">
        {{ problem || (preview ? result : '正在检查配置…') }}
      </p>
    </div>
    <div class="spread wrap">
      <p>当前生效 IP · {{ preview?.active || status.current.effective }}</p>
      <button
        type="button"
        class="btn primary"
        :disabled="busy || !changed || !preview || !!problem"
        @click="emit('save', preview!.effective)"
      >
        保存 CDN 设置
      </button>
    </div>
  </section>
</template>

<style scoped>
.cdn label {
  cursor: pointer;
}
.headers {
  border: 0;
  padding: 0;
  margin: 0;
  min-width: 0;
  gap: 10px;
}
legend {
  font-size: 14px;
  font-weight: 500;
  margin-bottom: 10px;
  padding: 0;
}
.choices,
dl {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 220px), 1fr));
  gap: 12px 18px;
}
.preview {
  background: var(--canvas);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 16px;
  gap: 12px;
}
dl,
dd {
  margin: 0;
}
dt {
  font-size: 12px;
  color: var(--gray);
  margin-bottom: 4px;
}
dd {
  font: 14px/1.5 monospace;
  overflow-wrap: anywhere;
}
.preview .link {
  font-size: 13px;
}
</style>
