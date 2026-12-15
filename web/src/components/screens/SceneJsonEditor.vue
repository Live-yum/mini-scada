<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Compartment, EditorState } from '@codemirror/state'
import { EditorView, keymap, lineNumbers } from '@codemirror/view'
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { searchKeymap } from '@codemirror/search'

const props = defineProps<{ text: string; disabled: boolean }>()
const emit = defineEmits<{ change: [text: string] }>()
const host = ref<HTMLElement>()
const editable = new Compartment()
let view: EditorView | undefined
let current = ''
function permissions() {
  return [EditorState.readOnly.of(props.disabled), EditorView.editable.of(!props.disabled)]
}
function state(text: string) {
  current = text
  return EditorState.create({
    doc: text,
    extensions: [
      editable.of(permissions()), lineNumbers(), history(),
      EditorView.contentAttributes.of({ 'aria-label': 'Scene JSON', spellcheck: 'false' }),
      keymap.of([...searchKeymap, ...historyKeymap, ...defaultKeymap]),
      EditorView.updateListener.of(update => {
        if (!update.docChanged) return
        current = update.state.doc.toString()
        emit('change', current)
      })
    ]
  })
}
onMounted(() => { view = new EditorView({ parent: host.value, state: state(props.text) }) })
watch(() => props.text, text => {
  // Editing echoes this same string through the parent. Keep cursor and undo history.
  if (text !== current) view?.setState(state(text))
})
watch(() => props.disabled, () => view?.dispatch({ effects: editable.reconfigure(permissions()) }))
onBeforeUnmount(() => view?.destroy())
</script>
<template><div ref="host" class="scene-source" @keydown.stop /></template>
<style scoped>
.scene-source{min-height:0;flex:1;border:1px solid var(--c-line);border-radius:5px;overflow:hidden}
.scene-source :deep(.cm-editor){height:100%;font-size:13px}
.scene-source :deep(.cm-scroller){font-family:Consolas,monospace;line-height:20px}
.scene-source :deep(.cm-gutters){background:var(--c-panel-2);color:var(--c-muted);border-color:var(--c-line)}
.scene-source:focus-within{border-color:var(--c-primary)}
</style>
