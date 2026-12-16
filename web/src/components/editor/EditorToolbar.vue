<script setup lang="ts">
import { onBeforeUnmount } from 'vue'
import type { ShapePreset } from '../../features/screens/editor/shapePresets'
const connections=[
 ['edge','节点连线','M5 4H9V14H13M5 4a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 14a2 2 0 1 1-4 0 2 2 0 1 1 4 0'],
 ['flow','节点管道','M5 3H10V13H13M5 5H8V15H13M5 4a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 14a2 2 0 1 1-4 0 2 2 0 1 1 4 0'],
 ['path','自由管道','M2 2H11V12H16V16H7V6H2Z'],
] as const
const polygons = [
  ['hexagon','六边形','M2 9 5.5 3h7L16 9l-3.5 6h-7z'],
  ['triangle','三角形','M9 2 16 16H2z'],
  ['star','五角星','M9 1.5l2 5h5.5L12 10l1.8 5.5L9 12.3l-4.8 3.2L6 10 1.5 6.5H7z'],
  ['sector','扇形','M9 2a7 7 0 1 0 7 7H9z'],
] as const
async function toggleFullscreen(){
  try {
    if (document.fullscreenElement) await document.exitFullscreen()
    else await document.documentElement.requestFullscreen()
  } catch { window.alert('浏览器未允许全屏，请使用 F11') }
}
const toolPaths = {'rect': 'M4 2.5h10v13H4z', 'ellipse': 'M9 2a7 7 0 1 1 0 14a7 7 0 1 1 0-14', 'line': 'M5 4h4v10h4M5 4a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 14a2 2 0 1 1-4 0 2 2 0 1 1 4 0', 'text': 'M2 16 9 2l7 14M5 10h8', 'undo': 'M7 5 3 9l4 4M3 9h8a3 3 0 0 1 0 6', 'redo': 'M11 5l4 4-4 4m4-4H7a3 3 0 0 0 0 6', 'grid': 'M5 2v14M13 2v14M2 5h14M2 13h14'}
const modePaths = {
 select:'M2 2l14 6-7 1-2 7z',
 pan:'M5 9V6a1 1 0 0 1 2 0v2-4a1 1 0 0 1 2 0v4-3a1 1 0 0 1 2 0v3-1a1 1 0 0 1 2 0v5l-2 3H8L4 11a1 1 0 0 1 1-2z',
 marquee:'M3 6V3h3m6 0h3v3m0 6v3h-3m-6 0H3v-3M7 3h4m4 4v4m-4 4H7M3 11V7',
 lasso:'M2 16l2-7 5 5zM5 8l3-3m2-2 5 5-2 3-5-5zM11 13l3-1',
 pipe:'M2 3h6v10h8M2 2v2M16 12v2M4 3v2h2v10h10',
}

const shortcuts = [
  ['画布操作','先点击画布或用 Tab 聚焦；输入时不触发'],
  ['放置图形','选工具后单击画布，或拖动定尺寸。Shift 保持比例，Enter 居中，Esc 取消'],
  ['编辑文本','双击；Enter 应用，Esc 取消'],
  ['撤销 / 重做','Ctrl/Cmd + Z / Shift + Z（Ctrl + Y 也可重做）'],
  ['复制 / 粘贴 / 原位复制','Ctrl/Cmd + C / V / D'],
  ['组合 / 解组','Ctrl/Cmd + G / Shift + G'],
  ['全选 / 删除 / 保存','Ctrl/Cmd + A / Delete / Ctrl/Cmd + S'],
  ['微移','方向键 1 像素；Shift + 方向键 10 像素'],
  ['平移 / 缩放 / 适配','空格 + 拖动 / + 或 - / F'],
  ['取消当前手势','Esc'],
  ['直角管线','Alt + 单击添加拐点；Shift 切换弯向'],
]
const props = defineProps<{
  saveDisabled?: boolean
  previewDisabled?: boolean
  rulersOn?: boolean
  leftHidden?: boolean
  rightHidden?: boolean
  placing?: string
  canEdit: boolean
  usable: boolean
  pending: boolean
  selectedCount: number
  multiSelected: boolean
  clipboard: string
  undoCount: number
  redoCount: number
  toolMode: 'select' | 'pan'
  selectionMode: 'rect' | 'lasso'
  gridOn: boolean
  gridSnapOn?: boolean
  zoomPercent: number
  pipeArmed?: boolean
  pipeMode?: 'edge'|'flow'|'path'|'orthogonal'
}>()
const emit = defineEmits<{
  'edit-menu': [name: 'duplicate' | 'group' | 'ungroup' | 'copy' | 'paste' | 'select-all' | 'clear-selection']
  tool: [mode: 'select' | 'pan']
  'selection-mode': [mode: 'rect' | 'lasso']
  'insert-node': []
  'find': []
  add: [type: 'rect' | 'ellipse' | 'polyline' | 'text']
  'add-component': [kind: 'valve' | 'pump']
  'add-curve': []
  'add-arrow': []
  'toggle-pipe': [mode?:'edge'|'flow'|'path'|'orthogonal']
  history: [direction: 'undo' | 'redo']
  align: [position: 'left' | 'center' | 'right' | 'top' | 'middle' | 'bottom']
  distribute: [axis: 'x' | 'y']
  'move-z': [delta: number]
  'toggle-grid': []
  'toggle-grid-snap': []
  zoom: [direction: number]
  'zoom-to': [value: number]
  shape: [kind: ShapePreset]
  panel: [kind: 'left' | 'right']
  save: []
  preview: []
  rulers: []
  fit: []
}>()
let drag: {id:number; x:number; zoom:number} | undefined
let nextZoom = 1
let frame = 0
function beginZoom(event:PointerEvent) {
  if (event.button!==0 || drag) return
  const handle = event.currentTarget as HTMLElement
  handle.setPointerCapture(event.pointerId)
  drag = {id:event.pointerId, x:event.clientX, zoom:props.zoomPercent/100}
}
function flushZoom(){
  frame=0
  emit('zoom-to',nextZoom)
}
function moveZoom(event:PointerEvent) {
  if (!drag || drag.id!==event.pointerId) return
  nextZoom=drag.zoom*(1+(event.clientX-drag.x)/200)
  if (!frame) frame=requestAnimationFrame(flushZoom)
}
function endZoom(event:PointerEvent){
  if (event.pointerId!==drag?.id) return
  drag=undefined
  if(frame){cancelAnimationFrame(frame);flushZoom()}
}
onBeforeUnmount(()=>{if(frame)cancelAnimationFrame(frame)})
function editMenu(name: 'duplicate' | 'group' | 'ungroup' | 'copy' | 'paste' | 'select-all' | 'clear-selection') { emit('edit-menu', name) }
function chooseTool(mode: 'select' | 'pan') { if(mode==='select')emit('selection-mode','rect');emit('tool', mode) }
function chooseSelectionMode(mode: 'rect' | 'lasso') { emit('selection-mode', mode) }
function addBasic(type: 'rect' | 'ellipse' | 'polyline' | 'text') { emit('add', type) }
function addComponent(kind: 'valve' | 'pump') { emit('add-component', kind) }
function addCurve() { emit('add-curve') }
function addArrow() { emit('add-arrow') }
function history(direction: 'undo' | 'redo') { emit('history', direction) }
function alignTo(position: 'left' | 'center' | 'right' | 'top' | 'middle' | 'bottom') { emit('align', position) }
function moveZ(delta: number) { emit('move-z', delta) }
function toggleGrid() { emit('toggle-grid') }
function zoomBy(direction: number) { emit('zoom', direction) }
function fit() { emit('fit') }
// Close the dropdown after a menu entry is chosen (same DOM behaviour in the
// browser; no-op when the renderer has no Element.closest).
function closeToolMenus(event: MouseEvent) {
  const el = event.currentTarget as HTMLElement | null
  if (!el || typeof el.closest !== 'function') return
  const details = el.closest('details') as HTMLDetailsElement | null
  if (details && details.open) details.open = false
}
</script>

<template>
  <div class="editor-tools" role="toolbar" aria-label="组态编辑工具条">
    <details class="tool-menu" name="editor-menu">
      <summary title="菜单" aria-label="编辑"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M2 5h14M2 9h14M2 13h14"/></svg><span class="visually-hidden">编辑</span></summary>
      <div class="tool-menu-body" @click="closeToolMenus">
        <slot name="file-menu"/>
        <button type="button" :disabled="pending" @click="emit('find')">查找标签</button>
        <button type="button" :disabled="!selectedCount||pending" @click="editMenu('duplicate')">复制图元</button>
        <button type="button" :disabled="!selectedCount||pending" @click="editMenu('group')">组合</button>
        <button type="button" :disabled="!selectedCount||pending" @click="editMenu('ungroup')">解组</button>
        <button type="button" :disabled="!selectedCount||pending" @click="editMenu('copy')">复制</button>
        <button type="button" :disabled="!canEdit||!clipboard||pending" @click="editMenu('paste')">粘贴</button>
        <button type="button" :disabled="!usable||pending" @click="editMenu('select-all')">全选</button>
        <button type="button" :disabled="!selectedCount||pending" @click="editMenu('clear-selection')">清空选择</button>
      </div>
    </details>
    <div class="tool-group" role="group" aria-label="工具模式">
      <button type="button" :class="{active:!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='rect'}" :aria-pressed="!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='rect'" title="选择图元（Ctrl / Shift 多选）" @click="chooseTool('select')"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="modePaths.select"/></svg><span class="visually-hidden">选择</span></button>
      <button type="button" :class="{active:!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='lasso'}" :aria-pressed="!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='lasso'" title="套索框选（Shift 追加）" @click="chooseSelectionMode('lasso')"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="modePaths.lasso"/></svg><span class="visually-hidden">套索</span></button>
    </div>
    <div class="tool-group" role="group" aria-label="基础图元">
      <button type="button" :disabled="!canEdit" :aria-pressed="placing==='ellipse'" :class="{active:placing==='ellipse'}" @click="addBasic('ellipse')" title="椭圆"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.ellipse"/></svg><span class="visually-hidden">椭圆</span></button>
      <button type="button" :disabled="!canEdit||pending" title="圆角矩形" aria-label="圆角矩形" :aria-pressed="placing==='rounded'" :class="{active:placing==='rounded'}" @click="emit('shape','rounded')">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><rect x="4" y="2" width="10" height="14" rx="2.5"/></svg>
      </button>
      <button type="button" :disabled="!canEdit" :aria-pressed="placing==='rect'" :class="{active:placing==='rect'}" @click="addBasic('rect')" title="矩形"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.rect"/></svg><span class="visually-hidden">矩形</span></button>
      <button v-for="[kind,label,path] in polygons" :key="kind" type="button" :disabled="!canEdit||pending" :aria-label="label" :title="label" :aria-pressed="placing===kind" :class="{active:placing===kind}" @click="emit('shape',kind)">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path :d="path"/></svg>
      </button>
      <button type="button" :disabled="!canEdit" :aria-pressed="placing==='text'" :class="{active:placing==='text'}" @click="addBasic('text')" title="文本"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.text"/></svg><span class="visually-hidden">文本</span></button>
      <button type="button" title="节点" aria-label="节点" :disabled="!canEdit||pending" :class="{active:placing==='node'}" :aria-pressed="placing==='node'" @click="emit('insert-node')">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M2 3h14v9H2zM9 12v3m-4 0h8"/></svg>
      </button>
      <button v-for="[mode,label,path] in connections" :key="mode" type="button" :disabled="!canEdit||pending"
        :aria-label="label" :title="label+(mode==='path'?'（逐点绘制，双击结束）':'（从一个节点拖到另一个节点）')"
        :aria-pressed="!!pipeArmed&&pipeMode===mode" :class="{active:pipeArmed&&pipeMode===mode}" @click="emit('toggle-pipe',mode)">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path :d="path"/></svg>
      </button>
    </div>
    <div class="tool-group" role="group" aria-label="泵阀组件">
      <button type="button" :disabled="!canEdit" :aria-pressed="placing==='polyline'" :class="{active:placing==='polyline'}" @click="addBasic('polyline')" title="直线"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path d="M2 16 16 2"/></svg><span class="visually-hidden">直线</span></button>

      <button type="button" :disabled="!canEdit||pending" :aria-pressed="placing==='curve'" :class="{active:placing==='curve'}" @click="addCurve()" title="曲线"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M5 4h2q3 0 3 3v5q0 2 3 2M5 4a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 14a2 2 0 1 1-4 0 2 2 0 1 1 4 0"/></svg><span class="visually-hidden">曲线</span></button>
      <button type="button" :disabled="!canEdit||pending" :class="{active:pipeArmed&&pipeMode==='orthogonal'}" :aria-pressed="!!pipeArmed&&pipeMode==='orthogonal'"
              title="点击起点与终点；Alt+点击添加拐点；Shift 改弯向；Backspace 退一步；Enter 提交；Esc 退出；靠近端口时吸附（Ctrl 暂停）" @click="emit('toggle-pipe')"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="modePaths.pipe"/></svg><span class="visually-hidden">直角管线</span></button>
      <span v-if="pipeArmed&&pipeMode==='orthogonal'" class="visually-hidden" role="status">直角管线开启。Alt+点击添加拐点，Shift 改弯向。</span>
    </div>
    <div class="supplementary-tools">
    <div class="tool-group auxiliary-tools">
      <button type="button" :disabled="!canEdit||pending" :aria-pressed="placing==='valve'" :class="{active:placing==='valve'}" @click="addComponent('valve')" title="阀门"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M2 5l14 10V5L2 15zM9 10V3M6 3h6"/></svg><span class="visually-hidden">阀门</span></button>
      <button type="button" :disabled="!canEdit||pending" :aria-pressed="placing==='pump'" :class="{active:placing==='pump'}" @click="addComponent('pump')" title="泵"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M9 3a6 6 0 1 0 .1 0H16v3h-2M7 6l5 3-5 3zM4 16h10"/></svg><span class="visually-hidden">泵</span></button>
      <button type="button" :disabled="!canEdit||pending" :aria-pressed="placing==='arrow'" :class="{active:placing==='arrow'}" @click="addArrow()" title="箭头"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M2 15 15 2M8 2h7v7"/></svg><span class="visually-hidden">箭头</span></button>
    </div>
    <details class="tool-menu" name="editor-menu">
      <summary title="对齐到画布或按选区等间距分布"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M2 2v14M5 5h11v3H5zM5 11h7v3H5z"/></svg><span class="visually-hidden">对齐</span></summary>
      <div class="tool-menu-body" @click="closeToolMenus">
        <button type="button" :aria-pressed="!!gridSnapOn" :disabled="!canEdit||pending" title="拖动松手时靠近网格就吸附；按住 Ctrl / Cmd 可临时跳过" @click="emit('toggle-grid-snap')">网格吸附</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('left')">左对齐</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('center')">水平居中</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('right')">右对齐</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('top')">顶对齐</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('middle')">垂直居中</button>
        <button type="button" :disabled="!selectedCount||pending" @click="alignTo('bottom')">底对齐</button>
        <button type="button" :disabled="selectedCount<3||pending" title="保持选区两端，水平等间距" @click="emit('distribute','x')">水平等间距</button>
        <button type="button" :disabled="selectedCount<3||pending" title="保持选区两端，垂直等间距" @click="emit('distribute','y')">垂直等间距</button>
      </div>
    </details>
    <details class="tool-menu" name="editor-menu">
      <summary title="调整层级顺序"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M1 6l8-4 8 4-8 4zM2 10l7 3 7-3M2 13l7 3 7-3"/></svg><span class="visually-hidden">层级</span></summary>
      <div class="tool-menu-body" @click="closeToolMenus">
        <button type="button" :disabled="!selectedCount||multiSelected||pending" @click="moveZ(1)">上移一层</button>
        <button type="button" :disabled="!selectedCount||multiSelected||pending" @click="moveZ(-1)">下移一层</button>
      </div>
    </details>
    <div class="tool-group extra-controls">
      <button type="button" :class="{active:!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='rect'}" :aria-pressed="!placing&&!pipeArmed&&toolMode==='select'&&selectionMode==='rect'" title="矩形框选（Shift 追加）" @click="chooseSelectionMode('rect')"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="modePaths.marquee"/></svg><span class="visually-hidden">框选</span></button>
      <button type="button" :class="{active:toolMode==='pan'}" :aria-pressed="toolMode==='pan'" title="拖动画布" @click="chooseTool('pan')"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="modePaths.pan"/></svg><span class="visually-hidden">平移</span></button>
      <details class="tool-menu help-menu" name="editor-menu">
        <summary aria-label="编辑器操作说明" title="编辑器操作说明"><svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><circle cx="9" cy="9" r="7"/><path d="M6.5 7a2.5 2.5 0 1 1 3.5 2.3L9 10v1M9 13h.1"/></svg></summary>
        <dl class="tool-menu-body help-body">
          <template v-for="[action, keys] in shortcuts" :key="action"><dt>{{action}}</dt><dd>{{keys}}</dd></template>
        </dl>
      </details>
    </div>
    </div>
    <div class="view-tools">
    <div class="tool-group history-tools" role="group" aria-label="撤销重做">
      <button type="button" :disabled="!undoCount||pending" @click="history('undo')" title="撤销"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.undo"/></svg><span class="visually-hidden">撤销</span></button>
      <button type="button" :disabled="!redoCount||pending" @click="history('redo')" title="重做"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.redo"/></svg><span class="visually-hidden">重做</span></button>
    </div>
    <span class="tool-sep" aria-hidden="true"></span>
    <div class="tool-group">
      <button type="button" title="显示或隐藏标尺" aria-label="标尺" :class="{active:rulersOn}" :aria-pressed="rulersOn" @click="emit('rulers')">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M3 15V3h12M6 3v3M9 3v2M12 3v3M3 7h2M3 10h3M3 13h2"/></svg>
      </button>
      <button type="button" :class="{active:gridOn}" :aria-pressed="gridOn" title="显示或隐藏画布网格" @click="toggleGrid()"><svg viewBox="0 0 18 18" class="tool-icon" aria-hidden="true"><path :d="toolPaths.grid"/></svg><span class="visually-hidden">网格</span></button>
    <span class="tool-sep" aria-hidden="true"></span>
      <button type="button" title="保存草稿 (Ctrl+S)" aria-label="保存当前画面" :disabled="saveDisabled||pending||!usable" @click="emit('save')">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M2.5 2.5h10l3 3v10h-13zM5 3v4h7V3M5 15v-5h8v5"/></svg>
      </button>
      <button type="button" title="草稿静态预览（无实时数据）" aria-label="草稿静态预览" :disabled="previewDisabled||pending||!usable" @click="emit('preview')">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M4 3 16 9 4 15z"/></svg>
      </button>
      <slot name="file-tools"/>
    </div>
    <span class="tool-sep" aria-hidden="true"></span>
    <div class="tool-zoom" role="group" aria-label="画布视图">
      <button type="button" title="缩小" aria-label="缩小" @click="zoomBy(-1)">−</button>
      <select class="zoom-readout" aria-label="画布缩放比例" title="画布缩放比例" :value="zoomPercent" @change="emit('zoom-to',Number(($event.target as HTMLSelectElement).value)/100)">
        <option v-for="percent in [...new Set([25,50,75,100,125,150,200,300,400,zoomPercent])].sort((a,b)=>a-b)" :key="percent" :value="percent">{{percent}}%</option>
      </select>
      <button type="button" title="放大" aria-label="放大" @click="zoomBy(1)">＋</button>

      <span class="zoom-drag" title="水平拖动调整缩放，双击恢复 100%" aria-hidden="true"
        @pointerdown="beginZoom" @pointermove="moveZoom" @pointerup="endZoom" @pointercancel="endZoom"
        @lostpointercapture="endZoom" @dblclick="emit('zoom-to',1)">
        <svg class="tool-icon" viewBox="0 0 18 18"><path d="M2 9h14M5 6L2 9l3 3m8-6 3 3-3 3"/></svg>
      </span>
      <button type="button" title="适配可视区域" @click="fit()"><svg class="tool-icon" aria-hidden="true" viewBox="0 0 18 18"><path d="M9 1v5m-2-2 2 2 2-2M9 17v-5m-2 2 2-2 2 2M1 9h5L4 7m2 2-2 2m13-2h-5l2-2m-2 2 2 2"/></svg><span class="visually-hidden">适配</span></button>
    <span class="tool-sep" aria-hidden="true"></span>
      <button v-for="side in (['left','right'] as const)" :key="side" type="button" :title="side==='left'?'切换资源面板':'切换检查器'"
        :aria-label="side==='left'?'切换资源面板':'切换检查器'" :aria-controls="`editor-panel-${side}`" :aria-pressed="side==='left'?!leftHidden:!rightHidden" @click="emit('panel',side)">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M2 3.5h14v11H2z"/><path :d="side==='left'?'M5 5v8':'M13 5v8'"/></svg>
      </button>
    <span class="tool-sep" aria-hidden="true"></span>
      <slot name="access-tools"/>
      <button type="button" title="切换全屏" aria-label="切换全屏" @click="toggleFullscreen">
        <svg class="tool-icon" viewBox="0 0 18 18" aria-hidden="true"><path d="M9 2v14M2 9h14M7 4l2-2 2 2M7 14l2 2 2-2M4 7 2 9l2 2M14 7l2 2-2 2"/></svg>
      </button>
    </div>
    </div>
  </div>
</template>

<style scoped>
/* 工具条 */
.editor-tools{display:flex;align-items:center;align-content:center;flex-wrap:wrap;column-gap:6px;row-gap:3px;flex:none;min-height:40px;padding:5px 10px;background:var(--c-panel);border-bottom:1px solid var(--c-line);z-index:8;position:relative}
.tool-group{display:flex;align-items:center;gap:2px;flex:none}
 .tool-group > button,.tool-zoom > button{min-height:28px;border:1px solid transparent;background:transparent;color:var(--c-text-2);padding:4px 7px;line-height:1.4;border-radius:var(--radius);white-space:nowrap}
.tool-group > button:hover:not(:disabled),.tool-zoom > button:hover:not(:disabled){background:var(--c-primary-soft);color:var(--c-primary-active)}
.tool-group > button.active,.tool-zoom > button.active{background:var(--c-primary);border-color:var(--c-primary);color:var(--ui-on-accent)}
.tool-sep{width:1px;height:20px;background:var(--c-line);margin:0 4px;flex:none}
.tool-menu{position:relative;flex:none}
.tool-menu > summary{list-style:none;cursor:pointer;margin:0;padding:4px 8px;border:1px solid transparent;border-radius:var(--radius);color:var(--c-text-2);white-space:nowrap;user-select:none}
.tool-menu > summary::-webkit-details-marker{display:none}
.tool-menu[open] > summary{background:var(--c-primary-soft);border-color:var(--c-line);color:var(--c-primary-active)}
.tool-menu-body{position:absolute;top:calc(100% + 5px);left:0;z-index:20;min-width:132px;display:grid;gap:2px;padding:5px;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius);box-shadow:var(--shadow)}
.tool-menu-body button{border:0;background:transparent;text-align:left;padding:5px 8px;border-radius:var(--radius);color:var(--c-text-2);white-space:nowrap}
.tool-menu-body button:hover:not(:disabled){background:var(--c-primary-soft);color:var(--c-primary-active)}
.tool-zoom{margin-inline-start:auto;display:flex;align-items:center;gap:2px;flex:none}
.zoom-readout{width:72px;min-height:26px;padding:2px 4px;text-align:center;color:var(--c-text-2);font-variant-numeric:tabular-nums}
.editor-tools button:focus-visible,.editor-tools summary:focus-visible{outline:2px solid var(--c-primary);outline-offset:1px}
.help-menu .help-body{left:auto;right:0;min-width:216px;margin:0;padding:8px 10px;gap:2px}.help-body dt{font-weight:600}.help-body dd{margin:0 0 5px;color:var(--c-text-2);font-size:12px}
.tool-icon{width:17px;height:17px;vertical-align:middle;display:inline-block;fill:none;stroke:currentColor;stroke-width:1.45;stroke-linecap:round;stroke-linejoin:round}
.tool-group[aria-label="工具模式"] button:nth-child(3){margin-left:5px}
.tool-group[aria-label="工具模式"] button:nth-child(n+3).active{color:var(--c-primary-active);background:var(--c-primary-soft);border-color:var(--c-line)}
@media(max-width:1140px){.editor-tools{flex-wrap:wrap;gap:4px}.tool-group>button,.tool-zoom>button{padding:3px 5px}}
.editor-tools{min-height:36px;padding:0 3px;gap:0;background:var(--c-panel-2);border:0;color:var(--c-text)}
.tool-group,.tool-zoom{gap:0}.tool-zoom{margin-left:0}.history-tools{margin-left:auto}
.editor-tools .tool-group>button,.editor-tools .tool-zoom>button,.editor-tools summary{display:grid;place-items:center;color:var(--c-text);width:28px;height:30px;padding:0;border:0}
.editor-tools .tool-group button.active,.editor-tools .tool-zoom button.active{color:var(--c-primary);background:transparent}
.tool-group[aria-label="工具模式"] button:nth-child(3){margin:0}
.tool-icon{stroke-width:1.22;width:18px;height:18px}.tool-sep{margin:0 2px;height:18px}
.zoom-readout{background:transparent;border:0;width:68px}
@media(max-width:860px){.editor-tools{padding:3px}.history-tools{margin-left:0}.tool-zoom{margin-left:auto}.tool-menu:not(:first-child) .tool-menu-body{right:0;left:auto}}


.editor-tools{padding:0;background:var(--c-panel-2);border-top:1px solid var(--c-nav)}
.editor-tools .tool-icon{stroke-width:1.08;color:inherit}
.editor-tools .tool-group>button,.editor-tools .tool-zoom>button,.editor-tools summary{height:28px;border-radius:0}
.editor-tools .tool-group>button:hover:enabled,.editor-tools .tool-zoom>button:hover:enabled,.editor-tools summary:hover{background:var(--c-line)}
.editor-tools .zoom-readout{width:47px;padding:0;color:var(--c-text);appearance:none;cursor:pointer}.zoom-readout option{color:var(--c-text)}
.editor-tools .zoom-readout:hover{background:var(--c-line)}
.editor-tools .tool-sep{margin:0 4px;background:var(--c-line)}
.editor-tools .history-tools{margin-left:0}
.editor-tools .tool-group[aria-label="工具模式"] button.active{background:none;color:var(--c-primary)}
@media(max-width:1080px){.editor-tools .tool-group>button,.editor-tools .tool-zoom>button,.editor-tools summary{width:25px}.editor-tools .tool-sep{margin:0 2px}}

.view-tools{display:flex;align-items:center;margin-left:auto;width:max-content;max-width:100%;flex:none}
.view-tools .tool-sep{width:1px;margin:0 2px}
.supplementary-tools{display:flex;align-items:center;gap:0;margin-left:10px;padding-left:6px;border-left:1px solid var(--c-line-light);color:var(--c-text-2)}
.supplementary-tools .tool-group>button,.supplementary-tools summary{color:var(--c-text-2)}
.supplementary-tools .help-menu .help-body{right:auto;left:0}
.extra-controls .zoom-readout{font:12px Arial,sans-serif}
.extra-controls .zoom-readout:hover{outline:1px solid var(--c-line-strong)}
.view-tools .history-tools,.view-tools .tool-zoom{margin:0}
.zoom-drag{display:grid;place-items:center;width:24px;height:28px;color:var(--c-text);cursor:ew-resize;user-select:none;touch-action:none}
.zoom-drag:hover{background:var(--c-line)}
.view-tools :slotted(button){display:grid;place-items:center;width:28px;height:28px;padding:0;background:none;border:0;color:inherit}
.view-tools :slotted(button:hover:enabled){background:var(--c-line)}
.view-tools :slotted(button[aria-pressed=true]){color:var(--c-primary)}
@media(max-width:1300px){.view-tools{width:auto}.supplementary-tools{margin-left:0;padding-left:0}.editor-tools .tool-group>button,.editor-tools .tool-zoom>button,.editor-tools summary{width:24px}.editor-tools .tool-sep{margin:0 1px}}
@media(max-width:1190px){
 .editor-tools{flex-wrap:wrap;gap:0}
 .supplementary-tools{order:3;width:100%;border:0;border-top:1px solid var(--c-line)}
 .view-tools{margin-left:auto}
 .supplementary-tools .help-menu .help-body{left:auto;right:0}
}
@media(max-width:740px){
 .view-tools{position:relative;width:100%;overflow-x:auto;overscroll-behavior-inline:contain}
 .view-tools>*{flex:none}
 .view-tools button:focus-visible{outline-offset:-2px}
 .supplementary-tools{flex-wrap:wrap}
}

.tool-menu-body :slotted(button){border:0;text-align:left;background:none;padding:5px 8px;font:inherit}
.tool-menu-body :slotted(button:hover){background:var(--c-primary);color:var(--ui-on-accent)}
.tool-menu-body button{font-size:12px;min-height:22px;padding:3px 8px}
.tool-menu-body button:hover:enabled{background:var(--c-primary);color:var(--ui-on-accent)}
@media(min-width:1301px) and (max-width:1430px){
 .editor-tools>.tool-group>button,.editor-tools>.tool-menu>summary,
 .editor-tools .supplementary-tools button,.editor-tools .supplementary-tools summary{width:24px}
 .supplementary-tools{margin-left:0;padding-left:0}
}
</style>
