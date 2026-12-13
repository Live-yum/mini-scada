import assert from 'node:assert/strict'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {test} from 'vitest'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {applySceneModel, applySceneModelChanges, createSceneState, drawScene} from '../src/shared/scene/renderer/sceneCanvas'

class Shape {
  constructor(props) { this.props=props; this.children=[] }
  setTransform(matrix) { this.matrix=matrix }
  add(shape) { this.children.push(shape) }
  on() {}
}
class Text extends Shape {}
const engine={Text}
const destination=()=>({children:[],add(shape){this.children.push(shape)},remove(shape){this.children=this.children.filter(item=>item!==shape)}})
const point='a'.repeat(32)
const text='RUN MSSV BPHH\n中文说明'
const source=(style={},bindings=[])=>({
  canvas:{width:320,height:160},layers:[{id:'main'}],
  objects:[{id:'source-label',type:'text',layerId:'main',transform:[1,0,0,1,20,30],geometry:{width:8,height:80,text},style:{fill:'#111111',fontSize:16,...style},bindings,actions:[]}],
})
function drawnProps(scene,dynamic=false) {
  const model=buildSceneModel(scene,{},dynamic),target=destination()
  assert.ok(model)
  drawScene(target,engine,model,1)
  assert.equal(target.children.length,1)
  return {model,props:target.children[0].props,node:target.children[0]}
}

test('source horizontal scale preserves the physical box and alignment anchor',()=>{
  for (const align of ['left','center','right']) {
    const original=source({textWrap:'none',textScaleX:0.8,textAlign:align})
    const {node,props}=drawnProps(original)
    assert.equal(props.width,10)
    assert.deepEqual(node.matrix,{a:0.8,b:0,c:0,d:1,e:20,f:30})
    const anchor={left:0,center:0.5,right:1}[align]
    assert.equal(node.matrix.e+node.matrix.a*props.width*anchor,20+8*anchor)
    assert.equal(original.objects[0].geometry.width,8)
  }
  for (const invalid of [0,-1,101,null,'0.8',Infinity,1e-12]) {
    const {node,props}=drawnProps(source({textScaleX:invalid}))
    assert.equal(props.width,8)
    assert.equal(node.matrix.a,1)
  }
})

test('text typography is passed using the canvas engine vertical alignment and italic properties',()=>{
  for(const align of ['top','middle','bottom']) {
    const {props}=drawnProps(source({textVAlign:align,fontStyle:'italic'}))
    assert.equal(props.verticalAlign,align)
    assert.equal(props.italic,true)
    assert.equal(Object.hasOwn(props,'textValign'),false)
    assert.equal(Object.hasOwn(props,'fontStyle'),false)
  }
  const {props}=drawnProps(source({textVAlign:'invalid',fontStyle:'invalid'}))
  assert.equal(props.verticalAlign,'top')
  assert.equal(props.italic,false)
})

test('explicit source line height scales with font size and rejects untrusted values',()=>{
  for(const size of [16,40]) {
    const {props}=drawnProps(source({fontSize:size,textLineHeight:1}))
    assert.equal(props.lineHeight,size)
  }
  for(const value of [null,'1',0,-1,0.49,3.01,Infinity,{}]) {
    assert.equal(drawnProps(source({textLineHeight:value})).props.lineHeight,undefined)
  }
})

test('top-anchored source line spacing preserves the first baseline under transforms',()=>{
  const ratio=292/256, scene=source({fontSize:12,textVAlign:'top',textLineHeight:ratio})
  const {node,props}=drawnProps(scene)
  assert.equal(props.lineHeight,12*ratio)
  assert.equal(node.matrix.f,30+(12-12*ratio)/2)
  assert.equal(scene.objects[0].transform[5],30,'render offset must not mutate stored geometry')
  scene.objects[0].transform=[0,1,-1,0,20,30]
  const rotated=drawnProps(scene).node.matrix
  assert.equal(rotated.e,20-(12-12*ratio)/2)
  assert.equal(rotated.f,30)
  assert.equal(drawnProps(source({fontSize:12,textVAlign:'middle',textLineHeight:ratio})).node.matrix.f,30)
})

test('source anchor inset moves right-aligned ink inward without changing the scene box',()=>{
  const scene=source({fontSize:14.667,textAlign:'right',textAnchorInset:1/6})
  const {node,props}=drawnProps(scene)
  assert.equal(props.textAlign,'right')
  assert.equal(node.matrix.e,17)
  assert.equal(scene.objects[0].transform[4],20)
  scene.objects[0].transform=[0,1,-1,0,20,30]
  const rotated=drawnProps(scene).node.matrix
  assert.equal(rotated.e,20);assert.equal(rotated.f,27)
  for(const invalid of [null,'0.1',0,-1,0.51,Infinity,{}]) {
    assert.equal(drawnProps(source({textAlign:'right',textAnchorInset:invalid})).node.matrix.e,20)
  }
  assert.equal(drawnProps(source({textAlign:'center',textAnchorInset:1/6})).node.matrix.e,20)
})

test('live values retain the source right anchor and inset when their length changes',()=>{
  const binding={property:'text',op:'identity',pointIds:[point],params:{},badPolicy:'placeholder'}
  const scene=source({fontSize:14.667,textAlign:'right',textAnchorInset:1/6},[binding])
  const target=destination(), state=createSceneState()
  applySceneModel(target,engine,buildSceneModel(scene,{[point]:{quality:'good',value:'888888.88'}},true),1,undefined,{},state)
  const node=target.children[0]
  const updated=buildSceneModel(scene,{[point]:{quality:'good',value:'12.4'}},true,new Set([point]))
  applySceneModelChanges(target,engine,updated,1,undefined,{},state,updated.changedIds)
  assert.equal(target.children[0],node)
  assert.equal(node.props.text,'12.4')
  assert.equal(node.props.textAlign,'right')
  assert.equal(node.matrix.e,17)
})

test('explicit no-soft-wrap survives serialized scene models and preserves text and geometry',()=>{
  const original=source({textWrap:'none'})
  const reopened=JSON.parse(JSON.stringify(original))
  for(const dynamic of [false,true]) {
    const {model,props}=drawnProps(reopened,dynamic)
    assert.equal(model.shapes[0].style.textWrap,'none')
    assert.equal(props.textWrap,'none')
    assert.equal(props.text,text,'Chinese and explicit newlines must be passed through without rewriting')
    assert.equal(props.width,8,'do not fake no-wrap by expanding the source geometry')
    assert.equal(props.height,80)
    assert.deepEqual(model.shapes[0].matrix,[1,0,0,1,20,30])
  }
  assert.deepEqual(original,reopened,'model/render does not backfill or mutate the stored scene')
})

test('missing and unrecognized textWrap keep the renderer default without leaking arbitrary options',()=>{
  const original=source()
  assert.equal(drawnProps(original).props.textWrap,undefined)
  assert.equal(Object.hasOwn(drawnProps(original).model.shapes[0].style,'textWrap'),false)
  for(const value of [null,'','normal','break','NONE',true,{run:'none'}]) {
    const {props}=drawnProps(source({textWrap:value}))
    assert.equal(props.textWrap,undefined)
    assert.equal(props.text,text)
    assert.equal(props.width,8)
  }
})

test('live text patches retain no-soft-wrap and replacing the scene clears a previous override on the existing node',()=>{
  const binding={property:'text',op:'identity',pointIds:[point],params:{},badPolicy:'placeholder'}
  const scene=source({textWrap:'none'},[binding]),target=destination(),state=createSceneState()
  const initial=buildSceneModel(scene,{[point]:{quality:'good',value:'RUN'}},true)
  applySceneModel(target,engine,initial,1,undefined,{},state)
  const node=target.children[0]
  assert.equal(node.props.textWrap,'none')
  const value='MSSV BPHH\n中文更新'
  const delta=buildSceneModel(scene,{[point]:{quality:'good',value}},true,new Set([point]))
  assert.deepEqual(delta.changedIds,['source-label'])
  applySceneModelChanges(target,engine,delta,1,undefined,{},state,delta.changedIds)
  assert.equal(target.children[0],node,'the live update reuses the existing text node')
  assert.equal(node.props.text,value)
  assert.equal(node.props.textWrap,'none')

  const restored=JSON.parse(JSON.stringify(scene))
  delete restored.objects[0].style.textWrap
  applySceneModel(target,engine,buildSceneModel(restored,{[point]:{quality:'good',value}},true),1,undefined,{},state)
  assert.equal(target.children[0],node)
  assert.equal(node.props.textWrap,undefined,'restoring a legacy scene must clear an old no-wrap setter value')
  assert.equal(node.props.text,value)
})

// Exercise the installed Leafer 2.3.4 row builder, not a copy of its wrapping
// algorithm. Only glyph widths are deterministic (8 units), so this checks
// newline/soft-wrap behavior without claiming browser font or pixel parity.
const built=await build({
  stdin:{contents:"export {createRows} from '@leafer-ui/text/src/TextRows'; export {Platform} from '@leafer/core'",resolveDir:fileURLToPath(new URL('..',import.meta.url)),loader:'ts'},
  bundle:true,write:false,format:'esm',platform:'node',logLevel:'silent',
})
const {createRows,Platform}=await import('data:text/javascript;base64,'+Buffer.from(built.outputFiles[0].text).toString('base64'))
function engineRows(props) {
  const previous=Platform.canvas
  Platform.canvas={measureText(content){return {width:[...content].length*8}}}
  try {
    const data={bounds:{x:0,y:0,width:props.width,height:props.height},rows:[],paraNumber:0}
    createRows(data,props.text,{__isCharMode:true,textWrap:props.textWrap??'normal',__letterSpacing:0,__wordSpacing:0,paraIndent:0,textCase:'none',autoSizeAlign:true})
    return data.rows.map(row=>row.text??row.words.flatMap(word=>word.data.map(item=>item.char)).join(''))
  } finally { Platform.canvas=previous }
}

test('the installed engine keeps narrow RUN/MSSV/BPHH and Chinese on explicit lines only when opted in',()=>{
  const optedIn=drawnProps(source({textWrap:'none'})).props
  assert.deepEqual(engineRows(optedIn),['RUN MSSV BPHH','中文说明'])
  assert.deepEqual(engineRows({...optedIn,text:'RUN\n\n中文说明'}),['RUN','','中文说明'],'explicit empty paragraphs remain present')
  const legacy=drawnProps(source()).props
  assert.ok(engineRows(legacy).length>2,'legacy text still follows Leafer normal soft wrapping')
  assert.equal(engineRows(legacy).join(''),'RUNMSSVBPHH中文说明','legacy line breaks do not delete glyphs')
})
