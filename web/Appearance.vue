<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api, notify, errorText, type Site } from './app'
import Modal from './Modal.vue'
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ close: [] }>()
const value = ref({ brand: '', color: '#345bf1', logo: '' })
const dark = ref(false),
  error = ref(''),
  busy = ref(true),
  loaded = ref(false)
const endpoint = 'sites/' + props.site.id + '/appearance'
onMounted(async () => {
  try {
    value.value = await api(endpoint)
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
    emit('close')
    notify('已更新组件外观')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <Modal title="组件外观" :busy="busy" @close="emit('close')">
    <div v-if="!loaded" class="notice">{{ error || '正在读取站点配置…' }}</div>
    <form v-else class="stack" @submit.prevent="submit">
      <div class="spread">
        <strong>{{ site.name }}</strong>
        <div class="segment">
          <button type="button" :class="{ on: !dark }" @click="dark = false">浅色</button>
          <button type="button" :class="{ on: dark }" @click="dark = true">深色</button>
        </div>
      </div>
      <div class="sample" :class="{ dark }">
        <div class="preview" :style="{ borderColor: value.color }">
          <span class="square" :style="{ borderColor: value.color }" />
          <div>
            <b>点击验证</b>
            <small>安全检查 · 工作量证明</small>
          </div>
          <div class="icon">
            <img :src="value.logo || '/mark.svg'" alt="" />
            <span>{{ value.brand || 'PowCaptcha' }}</span>
          </div>
        </div>
      </div>
      <label class="field">
        品牌名称
        <input v-model="value.brand" maxlength="18" placeholder="PowCaptcha" />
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
            <input style="display: none" type="file" accept="image/png,image/jpeg" @change="pick" />
          </label>
          <button class="link" v-if="value.logo" type="button" @click="value.logo = ''">
            恢复默认图标
          </button>
        </div>
        <small>PNG 或 JPEG，最大 256 × 256 像素、300 KiB。图标会公开展示。</small>
      </div>
      <p v-if="error" role="alert" class="notice danger">{{ error }}</p>
      <div class="form-actions">
        <button type="button" class="btn" @click="emit('close')">取消</button>
        <button class="btn primary" :disabled="!loaded || busy">保存外观</button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.sample {
  background: #f1f5ff;
  padding: 24px 12px;
  display: grid;
  place-items: center;
  border-radius: 12px;
}
.sample.dark {
  background: #131f39;
  color: white;
}
.preview {
  width: min(330px, 100%);
  display: flex;
  align-items: center;
  gap: 14px;
  min-height: 82px;
  background: white;
  border-radius: 10px;
  padding: 0 16px;
  border: 1px solid;
}
.dark .preview {
  background: #202b41;
}
.square {
  width: 24px;
  height: 24px;
  border: 2px solid;
  border-radius: 6px;
  flex: none;
}
.preview div {
  display: grid;
  gap: 4px;
  min-width: 0;
}
.preview small,
.icon span {
  font-size: 11px;
  opacity: 0.75;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.preview .icon {
  margin-left: auto;
  justify-items: center;
  max-width: 92px;
}
.icon img {
  width: 27px;
  height: 29px;
  object-fit: contain;
}
input[type='color'] {
  height: 34px !important;
  width: 58px !important;
  padding: 2px !important;
}
</style>
