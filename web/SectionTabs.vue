<script setup lang="ts" generic="K extends string">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps<{
  label: string
  items: Record<K, string>
  beforeChange?: () => Promise<boolean>
}>()
const current = defineModel<K>({ required: true })
const keys = computed(() => Object.keys(props.items) as K[])
const strip = ref<HTMLDivElement>()
const marker = ref<HTMLSpanElement>()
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
  const inset = parseFloat(getComputedStyle(active).paddingLeft) / 2
  marker.value!.style.transform = `translateX(${left + inset}px) scaleX(${active.offsetWidth - 2 * inset})`
  if (left < el.scrollLeft + 16) el.scrollLeft = left - 16
  else if (right > el.scrollLeft + el.clientWidth - 16) el.scrollLeft = right - el.clientWidth + 16
  showEdges()
}
onMounted(() => {
  resize = new ResizeObserver(reveal)
  resize.observe(strip.value!)
  for (const button of strip.value!.querySelectorAll('button')) resize.observe(button)
  reveal()
})
onBeforeUnmount(() => resize.disconnect())
watch(current, reveal, { flush: 'post' })

async function select(key: K) {
  if (key === current.value) return
  if (props.beforeChange && !(await props.beforeChange())) {
    strip.value?.querySelector<HTMLButtonElement>('[aria-pressed="true"]')?.focus()
    return
  }
  current.value = key
}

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
  void select(keys.value[next])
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
    <span ref="marker" class="marker" aria-hidden="true"></span>
    <button v-for="k in keys" :key="k" type="button" :aria-pressed="current === k" @click="select(k)">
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
.marker {
  position: absolute;
  bottom: 0;
  left: 0;
  width: 1px;
  height: 2px;
  pointer-events: none;
  background: var(--ring);
  transform-origin: left;
  transform: scaleX(0);
  transition: transform var(--settle) var(--ease-out);
}
button[aria-pressed='true'] {
  color: var(--brand);
  font-weight: 600;
}
@media (max-width: 600px) {
  button {
    font-size: 12.5px;
    padding-inline: 9px;
  }
}
</style>
