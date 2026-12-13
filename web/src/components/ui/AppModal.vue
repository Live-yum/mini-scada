<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

defineProps<{ label: string }>()
const emit = defineEmits<{ dismiss: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
let opener: HTMLElement | null = null

onMounted(() => {
  const active = typeof document === 'undefined' ? null : document.activeElement
  opener = typeof HTMLElement !== 'undefined' && active instanceof HTMLElement ? active : null
  dialog.value?.showModal?.()
})
onBeforeUnmount(() => {
  // Close while the element is still connected so the top layer releases
  // inertness before we restore focus to the action that opened it.
  dialog.value?.close?.()
  if (opener?.isConnected) opener.focus({ preventScroll: true })
})

function dismiss(event: Event) {
  event.preventDefault()
  emit('dismiss')
}
</script>

<template>
  <dialog ref="dialog" class="modal-mask app-modal" :aria-label="label"
    @cancel="dismiss" @click.self="dismiss">
    <slot />
  </dialog>
</template>

<style scoped>
.app-modal {
  box-sizing: border-box;
  width: 100%;
  height: 100%;
  max-width: none;
  max-height: none;
  margin: 0;
  border: 0;
  overflow: hidden;
  color: inherit;
}
.app-modal:not([open]) { display: none; }
.app-modal::backdrop { background: transparent; }
</style>
