<script setup lang="ts">
import { ref, watch } from 'vue'
import { CircleCheck, CircleAlert, X } from '@lucide/vue'
import { toast } from './app'

const hovered = ref(false)
const focused = ref(false)
let remaining = 0
watch([toast, hovered, focused], ([message, hover, focus], [previous], onCleanup) => {
  if (!message) {
    hovered.value = focused.value = false
    return
  }
  if (message !== previous) remaining = 3600
  if (hover || focus || message.type !== 'good') return

  const start = performance.now()
  const timer = window.setTimeout(() => (toast.value = null), remaining)
  onCleanup(() => {
    clearTimeout(timer)
    remaining -= performance.now() - start
  })
})
</script>

<template>
  <div class="toast-region" role="status" aria-live="polite" aria-atomic="true">
    <Transition name="toast">
      <div
        v-if="toast"
        :class="['toast', toast.type]"
        tabindex="0"
        @pointerenter="hovered = $event.pointerType === 'mouse'"
        @pointerleave="hovered = false"
        @focusin="focused = true"
        @focusout="focused = false"
      >
        <CircleCheck v-if="toast.type === 'good'" aria-hidden="true" />
        <CircleAlert v-else aria-hidden="true" />
        <span>{{ toast.text }}</span>
        <button type="button" class="icon-btn flat" aria-label="关闭提示" @click="toast = null">
          <X />
        </button>
      </div>
    </Transition>
  </div>
</template>
