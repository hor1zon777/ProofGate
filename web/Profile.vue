<script setup lang="ts">
import FormField from './FormField.vue'
import { ref } from 'vue'
import { api, errorText, notify, roleName, type User } from './app'
import Modal from './Modal.vue'
const dialog = ref<InstanceType<typeof Modal>>()

const props = defineProps<{ user: User }>()
const emit = defineEmits<{ close: [] }>()
const displayName = ref(props.user.displayName || '')
const email = ref(props.user.email || '')
const busy = ref(false)
const error = ref('')

async function save() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const profile = await api<Pick<User, 'displayName' | 'email'>>('profile', {
      displayName: displayName.value,
      email: email.value,
    })
    Object.assign(props.user, profile)
    await dialog.value?.close()
    notify('个人资料已保存')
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
    title="个人资料"
    :form-state="[displayName, email]"
    :busy="busy"
    @close="emit('close')"
  >
    <form class="stack" @submit.prevent="save">
      <div class="row">
        <b>{{ user.name }}</b>
        <span class="pill">{{ roleName[user.role] }}</span>
      </div>
      <label class="field">
        姓名
        <input
          v-model.trim="displayName"
          autocomplete="name"
          :placeholder="user.name"
          maxlength="64"
          :disabled="busy"
        />
      </label>
      <FormField label="电子邮件">
        <input
          v-model.trim="email"
          type="email"
          autocomplete="email"
          placeholder="未设置邮箱"
          maxlength="254"
          :disabled="busy"
        />
      </FormField>
      <p class="small">姓名和邮箱仅用于个人资料展示，登录账号保持不变。</p>
      <div v-if="error" class="notice danger" role="alert">{{ error }}</div>
      <div class="form-actions">
        <button type="button" class="btn" :disabled="busy" @click="dialog?.requestDismiss()">取消</button>
        <button class="btn primary" :disabled="busy">保存资料</button>
      </div>
    </form>
  </Modal>
</template>
<style scoped>
.row b {
  min-width: 0;
  overflow-wrap: anywhere;
}
.pill {
  flex: none;
}
</style>
