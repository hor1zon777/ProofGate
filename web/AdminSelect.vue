<script lang="ts">
const customPicker = CSS.supports('(appearance: base-select) and selector(::picker(select))')
</script>

<script setup lang="ts">
import { autoUpdate, computePosition, flip, offset, shift, size } from '@floating-ui/dom'
import { nextTick, onMounted, onUpdated, ref, shallowRef, useId, watch } from 'vue'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ ariaLabel?: string; disabled?: boolean; required?: boolean }>()
const model = defineModel<string | number>()
const id = useId()
const field = ref<HTMLSelectElement>()
const trigger = ref<HTMLButtonElement>()
const list = ref<HTMLElement>()
const container = shallowRef<HTMLElement>()
const options = shallowRef<HTMLOptionElement[]>([])
const label = ref('')
const open = ref(false)
const active = ref(-1)

// Read the actual options after Vue has applied v-model, including numeric values.
function sync() {
  if (customPicker) return
  const select = field.value!
  label.value = select.selectedOptions[0]?.label ?? ''
  if (select.disabled) open.value = false
}
onMounted(sync)
onUpdated(sync)

function close() {
  open.value = false
}
function outside(event: Event) {
  const target = event.target as Node
  if (!trigger.value?.contains(target) && !list.value?.contains(target)) close()
}
function show() {
  const select = field.value!
  const button = trigger.value!
  if (select.disabled || !select.options.length) return
  // Stay inside the current dialog or filter so its focus and dismissal rules still apply.
  container.value = button.closest<HTMLElement>('dialog, .filter-popover') ?? document.body
  options.value = Array.from(select.options)
  active.value =
    select.selectedOptions[0]?.disabled || select.selectedIndex < 0
      ? options.value.findIndex((option) => !option.disabled)
      : select.selectedIndex
  button.focus({ preventScroll: true })
  open.value = true
}
function choose(option: HTMLOptionElement) {
  const select = field.value!
  if (!open.value || select.disabled || option.disabled || !select.contains(option)) return
  close()
  if (option.selected) return
  select.selectedIndex = option.index
  select.dispatchEvent(new Event('input', { bubbles: true }))
  select.dispatchEvent(new Event('change', { bubbles: true }))
}
function reveal() {
  const panel = list.value
  const item = panel?.children[active.value] as HTMLElement | undefined
  if (!panel || !item) return
  if (item.offsetTop < panel.scrollTop) panel.scrollTop = item.offsetTop
  else if (item.offsetTop + item.offsetHeight > panel.scrollTop + panel.clientHeight)
    panel.scrollTop = item.offsetTop + item.offsetHeight - panel.clientHeight
}
function keydown(event: KeyboardEvent) {
  const key = event.key
  if (key === 'Tab') return close()
  const arrow = key === 'ArrowUp' || key === 'ArrowDown'
  if (!arrow && !(open.value && ['Escape', 'Enter', ' ', 'Home', 'End'].includes(key))) return
  event.preventDefault()
  event.stopPropagation()
  if (!open.value) return show()
  if (key === 'Escape') return close()
  if (key === 'Enter' || key === ' ') {
    if (active.value >= 0) choose(options.value[active.value])
    return
  }
  const step = key === 'ArrowUp' || key === 'End' ? -1 : 1
  const count = options.value.length
  const start = key === 'Home' ? -1 : key === 'End' ? count : active.value
  for (let i = start + step; i >= 0 && i < count; i += step) {
    if (!options.value[i].disabled) {
      active.value = i
      nextTick(reveal)
      break
    }
  }
}
watch(
  open,
  (shown, _, cleanup) => {
    if (!shown) return
    const button = trigger.value!
    const panel = list.value!
    const stop = autoUpdate(button, panel, async () => {
      const { x, y, placement } = await computePosition(button, panel, {
        strategy: 'fixed',
        placement: 'bottom-start',
        middleware: [
          offset(4),
          flip({ padding: 10 }),
          shift({ padding: 10 }),
          size({
            padding: 10,
            apply({ availableHeight, rects }) {
              panel.style.minWidth = rects.reference.width + 'px'
              panel.style.maxHeight = Math.min(340, availableHeight, innerHeight * 0.48) + 'px'
            },
          }),
        ],
      })
      panel.style.left = x + 'px'
      panel.style.top = y + 'px'
      panel.style.transformOrigin = placement.startsWith('top') ? 'bottom center' : 'top center'
      reveal()
    })
    document.addEventListener('pointerdown', outside)
    document.addEventListener('focusin', outside)
    cleanup(() => {
      stop()
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('focusin', outside)
    })
  },
  { flush: 'post' },
)
</script>

<template>
  <button
    v-if="!customPicker"
    ref="trigger"
    type="button"
    role="combobox"
    class="select-trigger"
    :disabled="props.disabled"
    :aria-label="props.ariaLabel"
    :aria-required="props.required"
    :aria-expanded="open"
    :aria-controls="open ? id : undefined"
    :aria-activedescendant="open && active >= 0 ? id + '-' + active : undefined"
    @click="open ? close() : show()"
    @keydown="keydown"
  >
    {{ label }}
  </button>
  <select
    ref="field"
    v-model="model"
    v-bind="$attrs"
    :disabled="props.disabled"
    :required="props.required"
    :aria-label="customPicker ? props.ariaLabel : undefined"
    :inert="!customPicker"
    :hidden="!customPicker"
    @invalid="trigger?.focus()"
  >
    <slot />
  </select>
  <Teleport v-if="container" :to="container">
    <Transition name="dropdown" appear>
      <div
        v-if="open"
        :id="id"
        ref="list"
        class="select-list"
        role="listbox"
        :aria-label="props.ariaLabel"
        @mousedown.prevent
      >
        <div
          v-for="(option, index) in options"
          :id="id + '-' + index"
          :key="index"
          role="option"
          :aria-selected="option.selected"
          :aria-disabled="option.disabled"
          :class="{ active: index === active }"
          @click="choose(option)"
        >
          {{ option.label }}
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
select[hidden] {
  display: none;
}
.select-trigger {
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
}
.select-list {
  position: fixed;
  z-index: 30;
  width: max-content;
  max-width: calc(100vw - 20px);
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 4px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface);
  box-shadow: var(--float);
  color: var(--dim);
  font-size: 15px;
  font-weight: 400;
}
[role='option'] {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 44px;
  padding: 7px 9px;
  border-radius: 6px;
  cursor: pointer;
  overflow-wrap: anywhere;
  user-select: none;
}
[aria-selected='true'] {
  color: var(--brand);
  background: var(--active);
}
[aria-selected='true']::after {
  content: '✓';
  margin-left: auto;
}
[aria-disabled='true'] {
  cursor: not-allowed;
  opacity: 0.5;
}
.active:not([aria-selected='true']) {
  background: var(--inset);
}
</style>
