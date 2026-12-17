<script setup lang="ts">
const code = defineModel<string>({ required: true })
</script>
<template>
  <label class="field">
    动态口令
    <input
      v-model.trim="code"
      type="text"
      inputmode="numeric"
      pattern="[0-9]{6}|[A-Za-z0-9_\-]{22}"
      autocomplete="one-time-code"
      maxlength="22"
      placeholder="输入新的 6 位口令"
      required
    />
    <small>可使用新的动态口令或一次性恢复码。</small>
  </label>
</template>
