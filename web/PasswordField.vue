<script setup lang="ts">
import { ref, useId } from 'vue'
import { Eye, EyeOff } from '@lucide/vue'

defineOptions({ inheritAttrs: false })
defineProps<{ label: string; disabled?: boolean }>()
const value = defineModel<string>({ required: true })
const shown = ref(false)
const id = useId()
</script>

<template>
  <div class="field">
    <label :for="id">{{ label }}</label>
    <div class="password-input">
      <input
        :id="id"
        v-bind="$attrs"
        v-model="value"
        :type="shown ? 'text' : 'password'"
        :disabled="disabled"
        required
      />
      <button
        type="button"
        :aria-label="shown ? '隐藏密码' : '显示密码'"
        :aria-controls="id"
        :disabled="disabled"
        @click="shown = !shown"
      >
        <EyeOff v-if="shown" />
        <Eye v-else />
      </button>
    </div>
  </div>
</template>

<style scoped>
.password-input {
  position: relative;
}
.password-input input {
  padding-right: 42px;
}
.password-input button {
  position: absolute;
  inset: 50% 4px auto auto;
  transform: translateY(-50%);
  display: grid;
  place-items: center;
  width: 32px;
  height: 30px;
  border-radius: 5px;
  color: var(--soft);
  transition: color var(--fast);
}
.password-input button:hover {
  color: var(--dim);
}
</style>
