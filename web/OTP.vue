<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import { APIError, app } from './app'
import InputOTP from './InputOTP'

const props = defineProps<{ otpOnly?: boolean; disabled?: boolean; login?: boolean }>()
const skip = computed(() => !props.login && !!app.user?.trusted)
const emit = defineEmits<{ complete: [] }>()
const code = defineModel<string>({ required: true })
const inputId = useId()
const useRecoveryCode = ref(false)

const invalid = ref(false)
const success = ref(false)

function showError(error: unknown, login = false) {
  success.value = false
  if (useRecoveryCode.value) return
  invalid.value =
    error instanceof APIError &&
    (error.code === 'invalid_code' || (login && error.code === 'access_denied'))
  if (!invalid.value && !login) return

  code.value = ''
  // The submitting form re-enables the fieldset in its finally block.
  void nextTick(() => document.getElementById(inputId)?.focus())
}
async function showSuccess() {
  if (skip.value) return
  invalid.value = false
  success.value = true
  await nextTick()
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  await new Promise((resolve) => setTimeout(resolve, reduced ? 250 : 550))
}
defineExpose({ showError, showSuccess })

function toggleRecoveryCode() {
  invalid.value = false
  code.value = ''
  useRecoveryCode.value = !useRecoveryCode.value
}
</script>

<template>
  <fieldset v-if="!skip" class="field otp-field" :disabled="disabled" :class="{ 'otp-success': success }">
    <div class="spread">
      <label :for="inputId">{{ useRecoveryCode ? '一次性恢复码' : '动态口令' }}</label>
      <span v-if="success" role="status" class="otp-confirmed">
        <svg viewBox="0 0 20 20" aria-hidden="true">
          <circle cx="10" cy="10" r="10" fill="currentColor" />
          <path
            d="M5.5 10.2 8.5 13.2 14.5 7"
            pathLength="1"
            fill="none"
            stroke="white"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
        验证成功
      </span>
      <button v-else-if="!otpOnly" type="button" class="link" @click="toggleRecoveryCode">
        {{ useRecoveryCode ? '使用动态口令' : '使用恢复码' }}
      </button>
    </div>
    <input
      v-if="useRecoveryCode"
      :id="inputId"
      v-model.trim="code"
      type="text"
      pattern="[A-Za-z0-9_\-]{22}"
      autocomplete="off"
      maxlength="22"
      placeholder="输入 22 位一次性恢复码"
      required
    />
    <InputOTP
      v-else
      :id="inputId"
      v-model="code"
      :invalid="invalid"
      @update:model-value="invalid = false"
      @complete="emit('complete')"
    />
  </fieldset>
</template>

<style scoped>
.otp-field {
  border: 0;
  padding: 0;
  margin: 0;
  width: min(100%, 360px);
  grid-template-columns: minmax(0, 1fr);
}
.otp-success > input:disabled {
  border-color: var(--green);
  color: var(--green);
  background-color: var(--good-bg);
  opacity: 1;
}
</style>
