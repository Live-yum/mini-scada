<script setup lang="ts">
defineProps<{
  placing?: boolean
  toolMode: 'select' | 'pan'
  selectionMode: 'rect' | 'lasso'
  pointer: { x: number; y: number } | null
  selectedCount: number
  selectedReadonly: boolean
  selectedReadonlyText: string
  gridOn: boolean
  error: string
  statusMessage: string
  objectCount: number
  bindingCount: number
  actionCount: number
  unboundCount: number
  warningCount: number
}>()
const emit = defineEmits<{ 'open-diagnostics': [] }>()
</script>

<template>
  <div class="editor-status" :class="{invalid:error}">
    <span v-if="placing" class="status-item" :title="statusMessage">绘图工具</span>
    <span v-else class="status-item" :title="toolMode==='select'?(selectionMode==='lasso'?'选择工具（套索）：拖出多边形选择图元，Shift 追加，拖动图元移动':'选择工具（框选）：点击图元多选，空白处拖拽矩形框选，Shift 追加'):'平移工具：拖动画布滚动'">{{toolMode==='select'?(selectionMode==='lasso'?'选择工具·套索':'选择工具·框选'):'平移工具'}}</span>
    <span class="status-sep" aria-hidden="true"></span>
    <span class="status-item status-coords">{{pointer ? ('X '+pointer.x+' · Y '+pointer.y) : '坐标 —'}}</span>
    <span class="status-sep" aria-hidden="true"></span>
    <span class="status-item" title="画面图元总数">图元 {{objectCount}}</span>
    <span class="status-item" title="已绑定测点的图元数">绑定 {{bindingCount}}</span>
    <span v-if="actionCount" class="status-item" title="配置了交互动作的图元数">动作 {{actionCount}}</span>
    <span class="status-item" title="未绑定测点的可绑定图元数">未绑定 {{unboundCount}}</span>
    <button type="button" class="status-item status-warn-button" title="展开诊断抽屉（占位图元与导入诊断）" @click="emit('open-diagnostics')">警告 {{warningCount}}</button>
    <span class="status-sep" aria-hidden="true"></span>
    <span class="status-item">选中 {{selectedCount}}</span>
    <abbr v-if="selectedReadonly" class="status-item status-readonly" :title="selectedReadonlyText" :aria-label="'只读：'+selectedReadonlyText">只读{{selectedReadonlyText?'：'+selectedReadonlyText:''}}</abbr>
    <span class="status-sep" aria-hidden="true"></span>
    <span class="status-item">{{gridOn?'网格开':'网格关'}}</span>
    <span class="status-grow"></span>
    <span class="status-item status-message" role="status" :class="{'status-error':!!error}" :title="statusMessage">{{statusMessage}}</span>
  </div>
</template>

<style scoped>
/* 状态栏 */
.editor-status{flex:none;display:flex;align-items:center;font-variant-numeric:tabular-nums;gap:8px;height:26px;padding:0 12px;overflow:hidden;background:var(--c-panel);border-top:1px solid var(--c-line);color:var(--c-text-2);font-size:11.5px;white-space:nowrap}
.status-sep{flex:none;width:1px;height:12px;background:var(--c-line)}
.status-grow{flex:1;min-width:4px}
.status-coords{min-width:104px;font-variant-numeric:tabular-nums}
.status-message{min-width:0;max-width:52%;overflow:hidden;text-overflow:ellipsis;color:var(--c-muted)}
.status-message.status-error{color:var(--c-bad)}
.status-readonly{color:var(--c-warn);max-width:32%;overflow:hidden;text-overflow:ellipsis}
.status-warn-button{flex:none;border:0;background:none;padding:0;font:inherit;color:var(--c-warn);cursor:pointer}
.status-warn-button:hover{text-decoration:underline}
.status-warn-button:focus-visible{outline:2px solid var(--ui-focus);outline-offset:1px}
.editor-status{padding:0 6px;gap:6px;height:23px;color:var(--c-muted)}
.editor-status.invalid .status-message{max-width:100%;margin-left:auto}
.editor-status.invalid>:not(.status-message){display:none}
@container (max-width:650px){
 .editor-status{gap:4px;font-size:11px}
 .editor-status [title*="测点"],.editor-status .status-sep{display:none}
}
@container (max-width:475px){
 .editor-status .status-item:first-child,.editor-status .status-readonly{display:none}
 .editor-status .status-coords{min-width:80px}
}

</style>
