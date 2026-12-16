<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref,useId,watch} from 'vue'
import {Compartment,EditorState,Prec,Transaction} from '@codemirror/state'
import {EditorView,keymap,highlightActiveLine,lineNumbers} from '@codemirror/view'
import {history,historyKeymap,defaultKeymap,indentWithTab,temporarilySetTabFocusMode} from '@codemirror/commands'
import {acceptCompletion,autocompletion,closeCompletion,completionKeymap,snippetKeymap} from '@codemirror/autocomplete'
import {setDiagnostics} from '@codemirror/lint'
import {javascript} from '@codemirror/lang-javascript'
import {syntaxHighlighting,HighlightStyle} from '@codemirror/language'
import {tags} from '@lezer/highlight'
import {completeTransform} from './transformCompletion'

const syntax=HighlightStyle.define([
 {tag:tags.keyword,color:'var(--c-primary)',fontWeight:'600'},
 {tag:tags.string,color:'var(--c-ok)'},
 {tag:[tags.number,tags.bool,tags.null],color:'var(--c-warn)'},
 {tag:tags.propertyName,color:'var(--c-text-2)'},
 {tag:tags.comment,color:'var(--c-muted)',fontStyle:'italic'},
])
const theme=EditorView.theme({
 '& .cm-tooltip':{backgroundColor:'var(--c-panel)',color:'var(--c-text)',borderColor:'var(--c-line)',borderRadius:'var(--radius)'},
 '& .cm-tooltip-autocomplete ul li[aria-selected]':{backgroundColor:'var(--c-primary)',color:'var(--ui-on-accent)'},
 '& .cm-completionDetail':{color:'inherit',opacity:'.88',fontSize:'.88em'},
 '& .cm-gutters':{backgroundColor:'var(--c-panel-2)',color:'var(--c-muted)',borderColor:'var(--c-line)'},
 '& .cm-lintRange-error':{textDecoration:'underline wavy var(--c-bad)',backgroundImage:'none'},
})
const source=defineModel<string>({required:true})
const props=defineProps<{error?:{message:string;from:number;to:number};disabled?:boolean}>()
const host=ref<HTMLElement>()
const hintId='transform-hint-'+useId(),errorId='transform-error-'+useId()
const editable=new Compartment()
const editability=()=>[EditorState.readOnly.of(!!props.disabled),EditorView.editable.of(!props.disabled)]
let view:EditorView|undefined
function updateDiagnostics(){
 if(!view)return
 const error=props.error
 const max=view.state.doc.length
 const visibleFrom=error?Math.max(0,Math.min(error.from,max-1)):0
 view.dispatch(setDiagnostics(view.state,error?[{
  from:visibleFrom,to:Math.min(max,Math.max(error.to,visibleFrom+1)),message:error.message,severity:'error',
 }]:[]))
}
onMounted(()=>{
 view=new EditorView({parent:host.value,doc:source.value,extensions:[
  // The popup is local and its options are synchronous. Once shown, Enter
  // must accept the selection even when the user presses it immediately.
  javascript(),history(),lineNumbers(),autocompletion({override:[completeTransform],defaultKeymap:false,interactionDelay:0}),
  // Try completion before indentation. Escape closes even a pending hint and
  // always arms temporary tab-focus mode without closing the surrounding modal.
  snippetKeymap.of([]),
  Prec.high(keymap.of([
   {key:'Tab',run:acceptCompletion},
   {key:'Escape',run:editor=>{closeCompletion(editor);return temporarilySetTabFocusMode(editor)}},
   ...completionKeymap.filter(binding=>binding.key!=='Escape'),
  ])),
  keymap.of([indentWithTab,...defaultKeymap,...historyKeymap]),
  highlightActiveLine(),syntaxHighlighting(syntax),theme,
  editable.of(editability()),EditorView.lineWrapping,
  EditorView.contentAttributes.of(()=>({
   'aria-label':'转换脚本','aria-describedby':props.error?hintId+' '+errorId:hintId,
   'aria-invalid':props.error?'true':'false','aria-multiline':'true',spellcheck:'false',
  })),
  EditorView.updateListener.of(update=>{if(update.docChanged)source.value=update.state.doc.toString()}),
 ]})
 updateDiagnostics()
})
watch(source,value=>{
 if(view&&view.state.doc.toString()!==value)
  view.dispatch({changes:{from:0,to:view.state.doc.length,insert:value},annotations:Transaction.addToHistory.of(false)})
})
watch(()=>props.disabled,()=>view?.dispatch({effects:editable.reconfigure(editability())}))
watch(()=>props.error,updateDiagnostics,{flush:'post'})
onBeforeUnmount(()=>view?.destroy())
</script>
<template>
 <div class="script">
  <p :id="hintId" class="visually-hidden">只编辑函数体，用 return 返回结果。输入前缀或按 Ctrl+空格查看提示，方向键选择，Tab 或 Enter 接受。没有提示时 Tab 缩进，Shift+Tab 反缩进。按 Esc 后再按 Tab 或 Shift+Tab 移出编辑器。</p>
  <!-- The frame is display-only: only the body is saved and interpreted. -->
  <pre class="signature"><i>/**
 * @param {any} value - 测点值
 * @param {number} quality - 质量码
 * @param {string} timestamp - 时间戳
 * @param {Object} data - 节点对象
 */</i>
<b>function</b> (value, quality, timestamp, data) {</pre>
  <div ref="host" class="body"></div>
  <div class="script-footer" aria-hidden="true">
   <pre class="signature">}</pre><span><kbd>Tab</kbd> 补全或缩进；<kbd>Esc</kbd> 后按 <kbd>Tab</kbd> 离开</span>
  </div>
  <p v-if="error" :id="errorId" class="status error" role="alert">{{error.message}}</p>
 </div>
</template>
<style scoped>
.script{min-width:0;border:1px solid var(--c-line);border-radius:var(--radius);color:var(--c-text-2);background:var(--c-panel)}
.signature{font:14px/22px Consolas,monospace;padding:5px 8px;margin:0;color:inherit;white-space:pre-wrap;overflow-wrap:anywhere}
.signature i{color:var(--c-ok)}
.signature b{font-weight:400;color:var(--c-primary)}
.script-footer{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;padding-right:8px;gap:0 8px}
.script-footer span{font-size:11px;color:var(--c-text-2);padding:3px 0}
.script-footer kbd{font:inherit;border:1px solid var(--c-line);border-radius:3px;padding:0 2px}
.status{padding:8px 12px;border-top:1px solid var(--c-line-light);margin:0;font-size:12px;line-height:1.55;overflow-wrap:anywhere}
.body{border-block:1px solid var(--c-line);font:14px/22px Consolas,monospace}
.body :deep(.cm-editor){min-height:100px;max-height:160px;font:inherit}
.body :deep(.cm-scroller){font:inherit;overflow:auto}
.body :deep(.cm-content){padding:6px}
.body :deep(.cm-activeLine){background:transparent;box-shadow:inset 0 0 0 1px var(--c-line)}
.body :deep(.cm-focused){outline:1px solid var(--c-primary);outline-offset:-1px}
.status.error{color:var(--c-bad)}
</style>
