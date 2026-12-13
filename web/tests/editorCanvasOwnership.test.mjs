import {test} from 'vitest'
import assert from 'node:assert/strict'
import {createEditorCanvasRegistry,reconcileEditorCanvas} from '../src/features/screens/editor/editorRetainedCanvas'
import {DEFAULT_LAYOUT} from '../src/features/screens/editor/editorLayout'
import {createPanelResizeInteraction} from '../src/features/screens/editor/editorPanelResizeInteraction'

test('a sparse repaint keeps unaffected nodes and does not query ordering',()=>{
 let rows=[{id:'a',n:1},{id:'b',n:1}],reads=0,orders=0
 const registry=createEditorCanvasRegistry()
 const adapter={
  sorted:()=>{reads++;return rows},
  select:ids=>rows.filter(x=>ids.has(x.id)),
  signature:r=>String(r.n),
  describe:()=>({kind:'rect'}),
  create:(id,object)=>({id,object,kind:'rect'}),
  update:(entry,row)=>{entry.object=row},
  remove:()=>{},
  reorder:()=>{orders++},
 }
 reconcileEditorCanvas(registry,adapter)
 const a=registry.positions.get('a'),b=registry.positions.get('b')
 rows=[{id:'a',n:2},rows[1]]
 reconcileEditorCanvas(registry,adapter,['a'])
 assert.equal(registry.positions.get('a'),a)
 assert.equal(registry.positions.get('b'),b)
 assert.deepEqual([reads,orders],[1,1])
 assert.equal(a.object.n,2)
 rows=[rows[0]]
 reconcileEditorCanvas(registry,adapter,['b'])
 assert.deepEqual(registry.order,['a'])
 assert.equal(registry.positions.has('b'),false)
})

test('panel gestures ignore another pointer and detach on cancellation or unmount',()=>{
 const t=new EventTarget()
 let layout={...DEFAULT_LAYOUT},saved=0
 const gesture=createPanelResizeInteraction(t,()=>layout,next=>{layout=next},()=>{saved++})
 function e(type,id,x){
  return Object.assign(new Event(type,{cancelable:true}),{pointerId:id,clientX:x,clientY:0,button:0})
 }
 const first=e('pointerdown',1,100)
 gesture.start('left',first)
 assert.equal(first.defaultPrevented,true)
 t.dispatchEvent(e('pointermove',2,130))
 assert.equal(layout.left,DEFAULT_LAYOUT.left)
 t.dispatchEvent(e('pointermove',1,130))
 assert.equal(layout.left,DEFAULT_LAYOUT.left+30)
 t.dispatchEvent(e('pointercancel',1,130))
 assert.equal(saved,1)
 t.dispatchEvent(e('pointermove',1,160))
 assert.equal(layout.left,DEFAULT_LAYOUT.left+30)
 gesture.start('left',e('pointerdown',3,130))
 gesture.stop()
 t.dispatchEvent(e('pointerup',3,130))
 assert.equal(saved,1)
})
