<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref,useId,watch} from 'vue'
import {Compartment,EditorState,Prec,Transaction} from '@codemirror/state'
import {EditorView,keymap,highlightActiveLine,lineNumbers} from '@codemirror/view'
import {history,historyKeymap,defaultKeymap} from '@codemirror/commands'
import {autocompletion,completionKeymap} from '@codemirror/autocomplete'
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
  Prec.high(keymap.of(completionKeymap)),keymap.of([...defaultKeymap,...historyKeymap]),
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
  <p :id="hintId" class="hint">在下方写转换语句，用 <code>return</code> 返回结果。输入前缀或按 <kbd>Ctrl</kbd>+<kbd>空格</kbd> 查看提示，方向键选择，<kbd>Enter</kbd> 接受。</p>
  <div ref="host" class="body"></div>
  <p v-if="error" :id="errorId" class="status error" role="alert">{{error.message}}</p>
  <details class="help">
   <summary>变量与示例</summary>
   <dl>
    <div><dt><code>value</code></dt><dd>测点值，可在本次转换内赋值</dd></div>
    <div><dt><code>quality</code></dt><dd>质量码：好 192、不确定 64、坏 0</dd></div>
    <div><dt><code>timestamp</code></dt><dd>采集接收时间</dd></div>
    <div><dt><code>data</code></dt><dd>只读图元与原始测点信息，输入 <code>data.</code> 查看字段</dd></div>
   </dl>
   <p>示例：<code>return Math.max(0, value * 2);</code></p>
   <p>仅支持受限表达式，不支持循环、网页对象或联网调用。</p>
  </details>
 </div>
</template>
<style scoped>
.script{min-width:0;border:1px solid var(--c-line);border-radius:var(--radius);color:var(--c-text-2);background:var(--c-panel)}
.hint,.status,.help{padding:8px 12px;margin:0;font-size:12px;line-height:1.55;overflow-wrap:anywhere}
.hint{color:var(--c-text-2)}
kbd{font:inherit;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:3px;padding:0 2px}
.body{border-block:1px solid var(--c-line);font:14px/22px Consolas,monospace}
.body :deep(.cm-editor){min-height:100px;max-height:160px;font:inherit}
.body :deep(.cm-scroller){font:inherit;overflow:auto}
.body :deep(.cm-content){padding:6px}
.body :deep(.cm-activeLine){background:transparent;box-shadow:inset 0 0 0 1px var(--c-line)}
.body :deep(.cm-focused){outline:1px solid var(--c-primary);outline-offset:-1px}
.help{border-top:1px solid var(--c-line-light)}
.help summary{cursor:pointer}
.help p{padding:0;margin:4px 0}
.help dl{margin:6px 0}
.help dl div{display:flex;gap:8px;flex-wrap:wrap}
.help dd{margin:0}
.status.error{color:var(--c-bad)}
</style>
