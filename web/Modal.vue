<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { X } from '@lucide/vue'
defineProps<{ title: string; large?: boolean; busy?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const el = ref<HTMLDialogElement>()
onMounted(() => el.value?.showModal())
onBeforeUnmount(() => el.value?.close())
</script>
<template>
  <dialog ref="el" :class="{ large }" @cancel.prevent="!busy && emit('close')" :aria-label="title">
    <header class="spread">
      <h2>{{ title }}</h2>
      <button class="icon-btn flat" type="button" :disabled="busy" aria-label="关闭" @click="emit('close')">
        <X />
      </button>
    </header>
    <div class="modal-body"><slot /></div>
  </dialog>
</template>
