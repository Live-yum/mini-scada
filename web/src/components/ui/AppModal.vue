<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

const props = defineProps<{
  label: string
  size?: 'small' | 'medium' | 'large'
  variant?: 'drawer'
  returnFocus?: HTMLElement | null
  retryFocusAfterLayout?: boolean
}>()
const emit = defineEmits<{ dismiss: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
let opener: HTMLElement | null = null
let pressedBackdrop = false

function focusIfAvailable(node: HTMLElement | null | undefined) {
  if (!node?.isConnected || node === document.body || node === document.documentElement || !node.getClientRects().length ||
      node.matches(':disabled') || node.closest('[inert], [hidden], dialog:not([open])')) return false
  node.focus({ preventScroll: true })
  return document.activeElement === node
}

onMounted(() => {
  const active = typeof document === 'undefined' ? null : document.activeElement
  opener = typeof HTMLElement !== 'undefined' && active instanceof HTMLElement ? active : null
  dialog.value?.showModal?.()
})
onBeforeUnmount(() => {
  // Close while the element is still connected so the top layer releases
  // inertness before we restore focus to the action that opened it.
  dialog.value?.close?.()
  if (typeof document === 'undefined' || focusIfAvailable(opener) || focusIfAvailable(props.returnFocus)) return
  // A responsive inspector can still hide the original action during Escape.
  // Retry only the same temporarily hidden element and never replace new focus.
  const target = opener
  if (!props.retryFocusAfterLayout || !target?.isConnected || target.getClientRects().length) return
  let frames = 2
  function retry() {
    const active = document.activeElement
    if (!document.hasFocus() || !target?.isConnected ||
        (active !== document.body && active !== document.documentElement)) return
    if (!focusIfAvailable(target) && --frames > 0) requestAnimationFrame(retry)
  }
  requestAnimationFrame(retry)
})

function dismiss(event: Event) {
  event.preventDefault()
  emit('dismiss')
}

function backdropDown(event: PointerEvent) {
  pressedBackdrop = event.isPrimary && event.button === 0 && event.target === event.currentTarget
}

function backdropClick(event: MouseEvent) {
  const beganOnBackdrop = pressedBackdrop
  pressedBackdrop = false
  // Releasing a pointer outside after selecting/dragging inside can otherwise
  // retarget the click to the dialog root. Only an intentional outside click closes.
  if (beganOnBackdrop) dismiss(event)
}
</script>

<template>
  <dialog ref="dialog" class="modal-mask app-modal" :aria-label="label" :data-modal-size="size" :data-modal-variant="variant"
    @cancel="dismiss" @pointerdown.capture="backdropDown" @pointercancel.capture="pressedBackdrop = false" @click.self="backdropClick">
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
/* A preset limits the card, not the full-screen, inert native dialog layer. */
.app-modal[data-modal-size] { padding: 16px; }
.app-modal[data-modal-size="small"] { --app-modal-width: 420px; }
.app-modal[data-modal-size="medium"] { --app-modal-width: 600px; }
.app-modal[data-modal-size="large"] { --app-modal-width: 920px; }
.app-modal[data-modal-size] > :deep(.modal-card) {
  max-inline-size: min(100%, var(--app-modal-width));
  max-block-size: min(100%, 900px);
}
.app-modal[data-modal-variant="drawer"] { align-items: stretch; justify-content: flex-end; padding: 0; }
.app-modal[data-modal-variant="drawer"] > :deep(.modal-card) { max-block-size: 100%; }
/* Native fields keep an opaque keyboard ring even where the global form
   skin uses a faint focus shadow. Element Plus fields use their own wrapper. */
.app-modal :deep(:is(input:not([type="hidden"], .el-input__inner, .el-select__input), select, textarea):focus-visible) {
  outline: 2px solid var(--ui-focus);
  outline-offset: 2px;
}
.app-modal:not([open]) { display: none; }
.app-modal::backdrop { background: transparent; }
</style>
