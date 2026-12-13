<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Widget } from '../web/protocol'

// In the host HTML load /sdk/1.4.1/powcaptcha.js before mounting.
const props = defineProps<{ site: string }>()
const container = ref<HTMLElement>()
const ready = ref(false),
  message = ref('')
let widget: Widget | undefined
function mount() {
  widget?.destroy()
  ready.value = false
  message.value = ''
  if (!container.value) return
  widget = window.PowCaptcha.render(container.value, {
    site: props.site,
    mode: 'managed',
    challenge: '/captcha/challenge',
    theme: 'auto',
    language: 'auto',
    onState: ({ phase }) => {
      ready.value = phase === 'solved'
      message.value = ''
    },
    onError: (text) => (message.value = text),
  })
}
onMounted(mount)
watch(() => props.site, mount)
onBeforeUnmount(() => widget?.destroy())
</script>
<template>
  <form method="post" action="/submit">
    <div ref="container"></div>
    <p aria-live="polite">{{ message }}</p>
    <button type="submit" :disabled="!ready">提交</button>
  </form>
</template>
