<script setup lang="ts" generic="K extends string">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps<{ label: string; items: Record<K, string> }>()
const current = defineModel<K>({ required: true })
const keys = computed(() => Object.keys(props.items) as K[])
const strip = ref<HTMLDivElement>()
let resize: ResizeObserver

function showEdges() {
  const el = strip.value!
  el.classList.toggle('more-left', el.scrollLeft > 1)
  el.classList.toggle('more-right', el.scrollLeft + el.clientWidth < el.scrollWidth - 1)
}
function reveal() {
  const el = strip.value!
  const active = el.querySelector<HTMLElement>('[aria-pressed="true"]')
  if (!active) return
  const left = active.offsetLeft
  const right = left + active.offsetWidth
  if (left < el.scrollLeft + 16) el.scrollLeft = left - 16
  else if (right > el.scrollLeft + el.clientWidth - 16) el.scrollLeft = right - el.clientWidth + 16
  showEdges()
}
onMounted(() => {
  resize = new ResizeObserver(reveal)
  resize.observe(strip.value!)
})
onBeforeUnmount(() => resize.disconnect())
watch(current, reveal, { flush: 'post' })

function move(event: KeyboardEvent) {
  const group = event.currentTarget as HTMLElement
  const buttons = group.querySelectorAll('button')
  const index = Array.from(buttons).indexOf(event.target as HTMLButtonElement)
  let next: number
  switch (event.key) {
    case 'Home':
      next = 0
      break
    case 'End':
      next = buttons.length - 1
      break
    case 'ArrowLeft':
      next = (index + buttons.length - 1) % buttons.length
      break
    case 'ArrowRight':
      next = (index + 1) % buttons.length
      break
    default:
      return
  }
  event.preventDefault()
  buttons[next].focus()
  current.value = keys.value[next]
}
</script>

<template>
  <div
    ref="strip"
    class="section-tabs"
    role="group"
    :aria-label="label"
    @keydown="move"
    @scroll="showEdges"
  >
    <button v-for="k in keys" :key="k" type="button" :aria-pressed="current === k" @click="current = k">
      {{ items[k] }}
    </button>
  </div>
</template>

<style scoped>
.section-tabs {
  display: flex;
  position: relative;
  max-width: 100%;
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scroll-padding-inline: 16px;
  scrollbar-width: none;
  box-shadow: inset 0 -1px var(--line);
}
.more-left,
.more-right {
  mask-image: linear-gradient(
    to right,
    transparent,
    black var(--left, 0px),
    black calc(100% - var(--right, 0px)),
    transparent
  );
}
.more-left {
  --left: 16px;
}
.more-right {
  --right: 16px;
}
button {
  position: relative;
  padding: 9px 14px 11px;
  font-size: 13px;
  font-weight: 500;
  color: var(--gray);
  transition: color var(--fast);
}
button:hover {
  color: var(--text);
}
button:focus-visible {
  outline-offset: -2px;
  border-radius: 6px;
}
button::after {
  content: '';
  position: absolute;
  inset: auto 8px 0;
  height: 2px;
  border-radius: 2px;
  background: var(--ring);
  opacity: 0;
  transform: scaleX(0.5);
  transition:
    transform 200ms var(--ease-out),
    opacity 200ms;
}
button[aria-pressed='true'] {
  color: var(--brand);
  font-weight: 600;
}
button[aria-pressed='true']::after {
  opacity: 1;
  transform: none;
}
@media (max-width: 600px) {
  button {
    font-size: 12.5px;
    padding-inline: 9px;
  }
  button::after {
    inset-inline: 5px;
  }
}
</style>
