<script setup lang="ts">
import { inject, nextTick, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { X } from '@lucide/vue'
import LoadingStatus from './LoadingStatus.vue'
import { confirmDiscard } from './app'
const props = defineProps<{ title: string; large?: boolean; busy?: boolean; formState?: object }>()
const emit = defineEmits<{ close: [] }>()
const el = ref<HTMLDialogElement>()
const closing = ref(false)
let pressedBackdrop = false
const askDiscard = inject(confirmDiscard)
let initial: string | undefined

// Capture the initial values once, including forms populated after mount.
// Replacing the model (e.g. restoring defaults) is still an edit.
watch(
  () => props.formState !== undefined,
  () => {
    initial = JSON.stringify(props.formState)
  },
  { immediate: true },
)

async function requestDismiss() {
  if (props.busy || closing.value) return
  if (props.formState && JSON.stringify(props.formState) !== initial) {
    if (!(await askDiscard?.()) || props.busy) return
  }
  await close()
}

// Backdrop events target the dialog itself, just like clicks on its border.
function onBackdrop(event: MouseEvent) {
  const dialog = el.value
  if (!dialog || event.target !== dialog || props.busy || closing.value) return false
  const { left, right, top, bottom } = dialog.getBoundingClientRect()
  return event.clientX < left || event.clientX >= right || event.clientY < top || event.clientY >= bottom
}
function dismissBackdrop(event: MouseEvent) {
  const dismiss = pressedBackdrop && onBackdrop(event)
  pressedBackdrop = false
  if (dismiss) void requestDismiss()
}

// Keep the dialog in the top layer until its exit and backdrop finish.
async function close(after = () => emit('close')) {
  const dialog = el.value
  if (!dialog?.open || closing.value) return
  closing.value = true
  await nextTick()
  const exit = dialog
    .getAnimations()
    .find((a) => a instanceof CSSAnimation && a.animationName === 'dialog-out')
  // Changing the reduced-motion setting can cancel an animation in progress.
  if (exit) await exit.finished.catch(() => {})
  // A second system dismissal may already have closed the native dialog.
  if (el.value !== dialog) return
  if (dialog.open) dialog.close()
  after()
}
// User actions request dismissal. Successful submissions can close directly.
defineExpose({ requestDismiss, close })
onMounted(() => el.value?.showModal())
onBeforeUnmount(() => el.value?.close())
</script>
<template>
  <dialog
    ref="el"
    :class="{ large, closing }"
    :inert="closing"
    :closedby="busy || closing ? 'none' : 'closerequest'"
    @pointerdown="pressedBackdrop = onBackdrop($event)"
    @pointercancel="pressedBackdrop = false"
    @click="dismissBackdrop"
    @cancel.prevent="requestDismiss"
    :aria-label="title"
  >
    <header class="spread">
      <h2>{{ title }}</h2>
      <LoadingStatus v-if="busy" class="icon-btn flat" :aria-label="'正在处理' + title" />
      <button v-else class="icon-btn flat" type="button" aria-label="关闭" @click="requestDismiss">
        <X />
      </button>
    </header>
    <div class="modal-body" :aria-busy="busy"><slot /></div>
  </dialog>
</template>
