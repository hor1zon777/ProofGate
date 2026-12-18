<script setup lang="ts">
import { nextTick, ref, onMounted, onBeforeUnmount } from 'vue'
import { X } from '@lucide/vue'
defineProps<{ title: string; large?: boolean; busy?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const el = ref<HTMLDialogElement>()
const closing = ref(false)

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
defineExpose({ close })
onMounted(() => el.value?.showModal())
onBeforeUnmount(() => el.value?.close())
</script>
<template>
  <dialog
    ref="el"
    :class="{ large, closing }"
    :inert="closing"
    :closedby="busy || closing ? 'none' : 'closerequest'"
    @cancel.prevent="!busy && close()"
    :aria-label="title"
  >
    <header class="spread">
      <h2>{{ title }}</h2>
      <button class="icon-btn flat" type="button" :disabled="busy" aria-label="关闭" @click="close()">
        <X />
      </button>
    </header>
    <div class="modal-body"><slot /></div>
  </dialog>
</template>
