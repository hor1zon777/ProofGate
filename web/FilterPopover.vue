<script setup lang="ts">
import { onBeforeUnmount, ref, useId, watch } from 'vue'
import { SlidersHorizontal } from '@lucide/vue'

defineProps<{ active: boolean }>()
defineEmits<{ reset: [] }>()
const open = ref(false)
const host = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()
const id = useId()

function outside(event: Event) {
  if (!host.value?.contains(event.target as Node)) open.value = false
}
function dismiss(event: KeyboardEvent) {
  // Let Escape close the nested select picker first.
  if (event.target instanceof HTMLOptionElement) return
  open.value = false
  trigger.value?.focus()
}
function listen() {
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
}
function stop() {
  document.removeEventListener('pointerdown', outside)
  document.removeEventListener('focusin', outside)
}
watch(open, (shown) => (shown ? listen() : stop()))
onBeforeUnmount(stop)
</script>

<template>
  <div ref="host" class="filter-popover" @keydown.esc="dismiss">
    <button
      ref="trigger"
      type="button"
      class="btn"
      :class="{ highlight: open || active }"
      aria-label="筛选"
      :aria-controls="id"
      :aria-expanded="open"
      @click="open = !open"
    >
      <SlidersHorizontal />
      筛选
      <span v-if="active" class="dot" aria-label="筛选已启用"></span>
    </button>
    <Transition name="dropdown">
      <div
        :id="id"
        v-show="open"
        :inert="!open"
        class="filter-panel stack"
        role="group"
        aria-label="筛选条件"
      >
        <div class="spread">
          <b>筛选条件</b>
          <button type="button" class="link" @click="$emit('reset')">重置筛选</button>
        </div>
        <slot />
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.filter-popover {
  position: relative;
}
.highlight {
  background: var(--active);
  border-color: var(--blue-edge);
  color: var(--brand);
}
.filter-panel {
  position: absolute;
  top: calc(100% + 6px);
  right: 0;
  z-index: 5;
  gap: 13px;
  width: 256px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 11px;
  box-shadow: var(--float);
  padding: 15px;
  transform-origin: top right;
}
.filter-panel :deep(:is(select, .select-trigger)) {
  width: 100%;
  max-width: 100%;
}
@media (max-width: 600px) {
  .filter-popover {
    position: static;
  }
  .filter-panel {
    left: 0;
    right: auto;
    width: 100%;
  }
}
</style>
