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
      pattern="[0-9]{6}"
      autocomplete="one-time-code"
      maxlength="6"
      placeholder="输入新的 6 位口令"
      required
    />
    <small>请使用验证器中新生成的口令，每个口令只能使用一次。</small>
  </label>
</template>
