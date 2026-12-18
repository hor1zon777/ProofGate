<script setup lang="ts">
import { onUpdated, ref, useId } from 'vue'

defineProps<{ label: string }>()
const message = ref('')
const errorId = useId()
const labelEl = ref<HTMLLabelElement>()
type Control = HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement

function updateError(field: Control) {
  message.value = field.validationMessage
  if (message.value) {
    field.setAttribute('aria-invalid', 'true')
    field.setAttribute('aria-errormessage', errorId)
  } else {
    field.removeAttribute('aria-invalid')
    field.removeAttribute('aria-errormessage')
  }
}
function validate(event: Event) {
  const field = event.target as Control
  if (event.type === 'invalid') {
    // Keep native constraint validation and replace its popup with the inline message.
    event.preventDefault()
    if (field === field.form?.querySelector('input:invalid, textarea:invalid, select:invalid')) {
      field.focus()
    }
  } else if (!message.value) return
  updateError(field)
}
// Resetting a draft or restoring defaults updates the value without an input event.
onUpdated(() => {
  const field = labelEl.value?.querySelector<Control>('input, textarea, select')
  if (message.value && field && message.value !== field.validationMessage) updateError(field)
})
</script>

<template>
  <div class="field">
    <label ref="labelEl" class="field" @invalid.capture="validate" @input="validate">
      <span class="field-label">{{ label }}</span>
      <slot />
    </label>
    <span v-if="message" :id="errorId" class="field-error" role="alert">{{ message }}</span>
  </div>
</template>

<style scoped>
.field:has(> :required:enabled:not([readonly])) .field-label::after {
  content: ' *' / '';
  color: var(--bad);
}
.field-error {
  color: var(--bad);
  font-size: 12px;
}
</style>
