import { computed, inject, ref, watch } from 'vue'
import { confirmDiscard } from './app'

export type PageEditor = {
  leave: () => Promise<boolean>
}

// A browser reload cannot wait for a Vue dialog. Register only while edits exist.
export function useBeforeUnload(changed: () => boolean) {
  function prompt(event: BeforeUnloadEvent) {
    event.preventDefault()
    event.returnValue = true
  }
  watch(
    changed,
    (dirty, _, cleanup) => {
      if (!dirty) return
      window.addEventListener('beforeunload', prompt)
      cleanup(() => window.removeEventListener('beforeunload', prompt))
    },
    { immediate: true },
  )
}

// Settings may be reloaded by unrelated actions on the same page. Keep the
// edited values until this form is saved or the user agrees to leave.
export function usePageForm<T extends object>() {
  const ask = inject(confirmDiscard)!
  const values = ref<T>()
  const saved = ref<string>()
  const changed = computed(() => JSON.stringify(values.value) !== saved.value)
  useBeforeUnload(() => changed.value)

  function load(next: T | undefined) {
    if (next && changed.value) return
    values.value = next
    markSaved()
  }
  function markSaved() {
    saved.value = JSON.stringify(values.value)
  }
  async function leave() {
    return !changed.value || ask()
  }
  return { values, changed, load, markSaved, leave }
}
