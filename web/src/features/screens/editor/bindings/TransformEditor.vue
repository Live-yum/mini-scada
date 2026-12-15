<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref} from 'vue'
import {EditorView,keymap,highlightActiveLine} from '@codemirror/view'
import {history,historyKeymap,defaultKeymap,indentWithTab} from '@codemirror/commands'
import {javascript} from '@codemirror/lang-javascript'
import {syntaxHighlighting,HighlightStyle} from '@codemirror/language'
import {tags} from '@lezer/highlight'

const syntax = HighlightStyle.define([
  {tag: tags.keyword, color: 'var(--c-primary)', fontWeight: '600'},
  {tag: [tags.string, tags.regexp], color: 'var(--c-ok)'},
  {tag: [tags.number, tags.bool, tags.null], color: 'var(--c-warn)'},
  {tag: tags.propertyName, color: 'var(--c-text-2)'},
  {tag: tags.comment, color: 'var(--c-muted)', fontStyle: 'italic'},
  {tag: tags.invalid, color: 'var(--c-bad)', textDecoration: 'underline'},
])
const source=defineModel<string>({required:true})
const host=ref<HTMLElement>()
let view:EditorView|undefined
onMounted(()=>{
 view=new EditorView({parent:host.value,doc:source.value,extensions:[
  javascript(),history(),keymap.of([indentWithTab,...defaultKeymap,...historyKeymap]),
  highlightActiveLine(),syntaxHighlighting(syntax),
  EditorView.contentAttributes.of({'aria-label':'转换脚本',spellcheck:'false'}),
  EditorView.updateListener.of(update=>{if(update.docChanged)source.value=update.state.doc.toString()})
 ]})
})
onBeforeUnmount(()=>view?.destroy())
</script>
<template>
 <div class="script">
  <pre><i>/**
 * @param {any} value - 测点值
 * @param {number} quality - 质量码
 * @param {string} timestamp - 时间戳
 * @param {Object} data - 节点对象
 */</i>
<b>function</b> (value, quality, timestamp, data) {</pre>
  <div ref="host" class="body"></div>
  <pre>}</pre>
 </div>
</template>
<style scoped>
.script{border:1px solid var(--c-line);color:var(--c-text-2);font:14px/22px Consolas,monospace;background:var(--c-panel)}
pre{font:inherit;padding:5px 8px;margin:0;background:transparent;color:inherit;white-space:pre-wrap;overflow-wrap:anywhere}
i{color:var(--c-ok)}b{font-weight:400;color:var(--c-primary)}
.body{border-block:1px solid var(--c-line)}
.body :deep(.cm-editor){height:clamp(96px,calc(100vh - 580px),180px);font:inherit}
.body :deep(.cm-scroller){font:inherit;overflow:auto}
.body :deep(.cm-content){padding:0 6px}
.body :deep(.cm-activeLine){background:transparent;box-shadow:inset 0 0 0 1px var(--c-line)}
.body :deep(.cm-focused){outline:1px solid var(--c-primary)}
</style>
