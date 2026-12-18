<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api, notify, errorText, type Site } from './app'
import type { Mode } from './protocol'
import Modal from './Modal.vue'
import './widget.css'
const dialog = ref<InstanceType<typeof Modal>>()
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ close: [] }>()
const modes: { id: Mode; name: string; desc: string }[] = [
  { id: 'click', name: '点击验证', desc: '点击验证框后开始计算' },
  { id: 'auto', name: '自动验证', desc: '页面加载后自动计算，显示验证框' },
  { id: 'managed', name: '托管', desc: '常规自动计算，加难时提示点击确认' },
  { id: 'invisible', name: '无感', desc: '自动在后台计算，隐藏验证框' },
]
const value = ref<{ mode: Mode; brand: string; color: string; logo: string; size: 'normal' | 'compact' }>({
  mode: 'click',
  brand: '',
  color: '#345bf1',
  logo: '',
  size: 'normal',
})
const previewCopy: Record<Exclude<Mode, 'invisible'>, [string, string]> = {
  click: ['点击验证', '安全检查 · 工作量证明'],
  auto: ['自动验证', '页面加载后自动在本机计算'],
  managed: ['托管验证', '常规自动 · 加难时点击确认'],
}
const dark = ref(false),
  error = ref(''),
  busy = ref(true),
  loaded = ref(false)
const endpoint = 'sites/' + props.site.id + '/appearance'
onMounted(async () => {
  try {
    const res = await api<Partial<typeof value.value>>(endpoint)
    value.value = {
      mode: res.mode && modes.some((m) => m.id === res.mode) ? res.mode : 'click',
      brand: res.brand || '',
      color: res.color || '#345bf1',
      logo: res.logo || '',
      size: res.size === 'compact' ? 'compact' : 'normal',
    }
    loaded.value = true
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
})
function pick(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  error.value = ''
  input.value = ''
  if (!['image/png', 'image/jpeg'].includes(file.type) || file.size > 300 * 1024) {
    error.value = '请选择 300 KiB 以内的 PNG 或 JPEG'
    return
  }
  busy.value = true
  const reader = new FileReader()
  reader.onloadend = () => (busy.value = false)
  reader.onload = () => (value.value.logo = String(reader.result))
  reader.onerror = () => (error.value = '读取文件失败')
  reader.readAsDataURL(file)
}
async function submit() {
  if (!loaded.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api(endpoint, value.value)
    await dialog.value?.close()
    notify('已更新组件外观')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <Modal
    ref="dialog"
    title="外观与交互"
    :form-state="loaded ? value : undefined"
    :busy="busy"
    @close="emit('close')"
  >
    <p v-if="!loaded && busy" class="notice">正在读取站点配置</p>
    <div v-else-if="!loaded" class="notice danger">{{ error }}</div>
    <form v-else class="stack" @submit.prevent="submit">
      <div class="spread wrap">
        <strong>{{ site.name }}</strong>
        <div class="segment" role="group" aria-label="预览主题">
          <button type="button" :aria-pressed="!dark" :class="{ on: !dark }" @click="dark = false">
            浅色
          </button>
          <button type="button" :aria-pressed="dark" :class="{ on: dark }" @click="dark = true">
            深色
          </button>
        </div>
      </div>
      <div class="sample preview-mat" :class="{ dark, compact: value.size === 'compact' }">
        <div v-if="value.mode === 'invisible'" class="invisible-preview">
          <b>正在本机验证…</b>
          <small>无感模式隐藏验证框，仅保留无障碍状态文本与失败重试入口。</small>
        </div>
        <div v-else class="widget preview" :style="{ '--primary': value.color }">
          <span class="selector" />
          <span class="caption">
            <b>{{ previewCopy[value.mode][0] }}</b>
            <small>{{ previewCopy[value.mode][1] }}</small>
          </span>
          <span class="emblem">
            <img :src="value.logo || '/mark.svg'" alt="" />
            <strong>{{ value.brand || 'ProofGate' }}</strong>
          </span>
        </div>
      </div>
      <div class="field">
        交互模式
        <div class="sizes" role="group" aria-label="交互模式">
          <button
            type="button"
            v-for="m in modes"
            :key="m.id"
            :aria-pressed="value.mode === m.id"
            @click="value.mode = m.id"
          >
            <b>{{ m.name }}</b>
            <small>{{ m.desc }}</small>
          </button>
        </div>
        <small>由服务端统一下发，无需在前端传入 mode；如网页指定了外部按钮 trigger，则按按钮触发。</small>
      </div>
      <div class="field">
        组件尺寸
        <div class="sizes" role="group" aria-label="组件尺寸">
          <button
            type="button"
            v-for="s in ['normal', 'compact'] as const"
            :key="s"
            :aria-pressed="value.size === s"
            @click="value.size = s"
          >
            <b>{{ s === 'compact' ? '紧凑型' : '标准型' }}</b>
            <small>{{ s === 'compact' ? '258 × 60' : '330 × 82' }}</small>
          </button>
        </div>
        <small>紧凑型保留图标，隐藏品牌名称和辅助文字。网页指定的尺寸优先。</small>
      </div>
      <label class="field">
        品牌名称
        <input v-model="value.brand" maxlength="18" placeholder="ProofGate" />
      </label>
      <label class="field">
        主题色（焦点与计算进度）
        <div class="row">
          <input v-model="value.color" type="color" />
          <code>{{ value.color }}</code>
        </div>
      </label>
      <div class="field">
        品牌图标
        <div class="tools">
          <label class="btn">
            选择图片
            <input type="file" accept="image/png,image/jpeg" @change="pick" />
          </label>
          <button class="link" v-if="value.logo" type="button" @click="value.logo = ''">
            恢复默认图标
          </button>
        </div>
        <small>PNG 或 JPEG，最大 256 × 256 像素、300 KiB。图标会公开展示。</small>
      </div>
      <p v-if="error" role="alert" class="notice danger">{{ error }}</p>
      <div class="form-actions">
        <button type="button" class="btn" @click="dialog?.requestDismiss()">取消</button>
        <button class="btn primary" :disabled="!loaded || busy">保存外观</button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.sample {
  container: verification / inline-size;
  min-height: 130px;
  grid-template-columns: minmax(0, 1fr);
  padding: 24px 12px;
  display: grid;
  place-items: center;
  border-radius: 12px;
}
.sample .preview {
  width: min(330px, 100%);
  box-shadow: var(--shadow);
}
.sample.compact .preview {
  width: min(258px, 100%);
}
.invisible-preview {
  display: grid;
  gap: 6px;
  text-align: center;
  max-width: 330px;
  padding: 14px 18px;
  border-radius: 10px;
  border: 1px dashed var(--edge);
  background: var(--surface);
  color: var(--fg);
}
.invisible-preview small {
  color: var(--dim);
}
.preview:hover,
.preview:hover .selector,
form:has(input[type='color']:focus) :is(.preview, .selector) {
  border-color: var(--primary);
}
.sizes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.sizes button {
  display: grid;
  grid-template-columns: 1fr auto;
  align-items: center;
  text-align: left;
  gap: 6px;
  padding: 10px 12px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 10px;
  color: var(--fg);
  transition:
    background-color var(--fast),
    border-color var(--fast),
    box-shadow var(--fast);
}
.sizes button::after {
  content: '';
  grid-area: 1 / 2;
  width: 14px;
  height: 14px;
  border: 1px solid var(--edge);
  border-radius: 50%;
  box-sizing: border-box;
  background: var(--input);
}
.sizes button:hover {
  border-color: var(--edge);
}
.sizes button[aria-pressed='true'] {
  border-color: var(--primary);
  box-shadow: 0 0 0 1px var(--primary);
  background: var(--active);
}
.sizes button[aria-pressed='true']::after {
  border: 5px solid var(--primary);
  background: white;
}
.sizes small {
  grid-column: 1/-1;
  font-variant-numeric: tabular-nums;
}
label.btn {
  position: relative;
  cursor: pointer;
}
label.btn:focus-within {
  outline: 2px solid var(--ring);
  outline-offset: 2px;
}
input[type='file'] {
  position: absolute;
  inset: 0;
  padding: 0;
  height: 100%;
  opacity: 0;
  cursor: pointer;
}
</style>
