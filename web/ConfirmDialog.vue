<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef, useId } from 'vue'
import Modal from './Modal.vue'

type Question = {
  title: string
  message: string
  action: string
  destructive?: boolean
}
const description = useId()
const dialog = ref<InstanceType<typeof Modal>>()
const question = shallowRef<Question & { resolve: (accepted: boolean) => void }>()

function ask(options: Question) {
  if (question.value) return Promise.resolve(false)
  return new Promise<boolean>((resolve) => {
    question.value = { ...options, resolve }
  })
}
function finish(accepted: boolean) {
  const current = question.value
  question.value = undefined
  current?.resolve(accepted)
}
onBeforeUnmount(() => finish(false))
defineExpose({ ask })
</script>

<template>
  <Modal
    v-if="question"
    ref="dialog"
    :title="question.title"
    :aria-describedby="description"
    @close="finish(false)"
  >
    <div class="stack">
      <p :id="description">{{ question.message }}</p>
      <div class="form-actions">
        <button type="button" class="btn" autofocus @click="dialog?.close()">取消</button>
        <button
          type="button"
          class="btn"
          :class="question.destructive ? 'destructive' : 'primary'"
          @click="dialog?.close(() => finish(true))"
        >
          {{ question.action }}
        </button>
      </div>
    </div>
  </Modal>
</template>

<style scoped>
p {
  color: var(--dim);
  line-height: 1.7;
  overflow-wrap: anywhere;
}
</style>
