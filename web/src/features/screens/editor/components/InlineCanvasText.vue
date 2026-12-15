<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { CSSProperties } from 'vue'

const props = defineProps<{ initial: string; placement: CSSProperties }>()
const emit = defineEmits<{ finish: [value: string]; cancel: [] }>()
const field = ref<HTMLTextAreaElement | null>(null)
let settled = false

function finish() {
  if (settled) return
  settled = true
  emit('finish', field.value?.value ?? props.initial)
}
function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape') {
    event.preventDefault()
    settled = true
    emit('cancel')
  } else if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    finish()
  }
}
onMounted(() => {
  field.value?.focus({ preventScroll: true })
  field.value?.select()
})
</script>

<template>
  <textarea ref="field" class="inline-canvas-text" :style="placement" :value="initial"
    aria-label="编辑画布文字" maxlength="1000" spellcheck="false"
    @pointerdown.stop @pointermove.stop @pointerup.stop @click.stop @dblclick.stop
    @keydown.stop="onKeydown" @blur="finish" />
</template>

<style scoped>
.inline-canvas-text {
  position: absolute;
  z-index: 5;
  display: block;
  box-sizing: border-box;
  min-width: 0;
  padding: 2px 4px;
  border: 1px solid var(--c-primary, var(--c-primary));
  outline: 1px solid var(--c-primary, var(--c-primary));
  appearance: none;
  resize: none;
  color: var(--c-text, var(--c-text));
  background: var(--c-panel, var(--c-panel));
  line-height: 1.15;
}
</style>
