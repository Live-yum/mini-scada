import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'
import {drawScene} from '../src/shared/scene/renderer/sceneCanvas'
class Shape{constructor(props){this.props=props;this.events={}}setTransform(m){this.matrix=m}add(v){(this.children??=[]).push(v)}on(name,fn){this.events[name]=fn}}
class Rect extends Shape{} class Ellipse extends Shape{} class Text extends Shape{} class Line extends Shape{} class Group extends Shape{} class Image extends Shape{}
const engine={Rect,Ellipse,Text,Line,Group,Image,PointerEvent:{TAP:'tap'}}
const binding={property:'visible',op:'bool',pointIds:['p'],params:{},badPolicy:'placeholder'}
const scene={canvas:{width:100,height:80},layers:[{id:'main'}],objects:[
 {id:'g',type:'group',layerId:'main',transform:[2,0,0,2,10,5],geometry:{},style:{},bindings:[binding],actions:[]},
 {id:'r',type:'rect',layerId:'main',parentId:'g',transform:[1,0,0,1,3,4],geometry:{width:10,height:20},style:{fill:'#123456'},bindings:[],actions:[]},
 {id:'l',type:'polyline',layerId:'main',transform:[1,0,0,1,0,0],geometry:{closed:false,points:[{x:0,y:0},{x:3,y:4}]},style:{stroke:'#000'},bindings:[],actions:[]},
 {id:'u',type:'image',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:20,height:20},style:{},bindings:[],actions:[]}
]}
function target(){return {children:[],add(v){this.children.push(v)}}}
test('runtime uses parent transforms, binding visibility, and explicit unsupported placeholders',()=>{
 const model=buildSceneModel(scene,{p:{quality:'good',value:true}},true);const dst=target();drawScene(dst,engine,model,0.5)
 const rect=dst.children.find(v=>v instanceof Rect);assert.deepEqual(rect.matrix,{a:1,b:0,c:0,d:1,e:8,f:6.5});assert.equal(rect.props.hittable,false)
 const line=dst.children.find(v=>v instanceof Line);assert.deepEqual(line.props.points,[{x:0,y:0},{x:3,y:4}]);assert.equal(line.props.fill,undefined)
 assert.ok(dst.children.some(v=>v instanceof Group));assert.ok(model.issues.includes('图片资源无效'))
 const hidden=buildSceneModel(scene,{p:{quality:'good',value:false}},true),dst2=target();drawScene(dst2,engine,hidden,1);assert.ok(!dst2.children.some(v=>v instanceof Rect))
 const bad=buildSceneModel(scene,{p:{quality:'bad',value:false}},true);assert.ok(bad.shapes.find(x=>x.id==='r').visible);assert.ok(bad.issues.includes('可见性质量不可靠'))
})
test('static preview never executes live bindings',()=>{
 const model=buildSceneModel(scene,{p:{quality:'good',value:false}},false);assert.equal(model.shapes.find(x=>x.id==='r').visible,true);assert.ok(model.issues.includes('静态预览不执行绑定或动作'))
})
test('invalid transform is reported and never rendered at a fabricated position',()=>{
 const model=buildSceneModel({...scene,objects:[{id:'bad',type:'rect',layerId:'main',transform:null,geometry:{width:5,height:5},style:{},bindings:[],actions:[]}]},{},true)
 assert.equal(model.shapes.length,0);assert.ok(model.issues.includes('图元变换无效'))
})
test('only visible shapes with a unique direct point binding can request details',()=>{
 const id='a'.repeat(32),other='b'.repeat(32)
 const b=(point,property='fill')=>({property,op:'identity',pointIds:[point],params:{}})
 const shape=(name,bindings,extra={})=>({id:name,type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{fill:'#123456'},bindings,actions:[],...extra})
 const objects=[shape('direct',[b(id),b(id,'stroke')]),shape('ambiguous',[b(id),b(other,'stroke')]),shape('action',[],{actions:[{type:'unknown',pointId:id}]}),shape('unsupported',[{...b(id),params:{_unsupported:true}}]),shape('invisible',[{property:'visible',op:'bool',pointIds:[id],params:{}}]),{id:'group',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{},style:{},bindings:[b(id)],actions:[]},shape('child',[],{parentId:'group'})]
 const model=buildSceneModel({canvas:{width:100,height:100},layers:[{id:'main'}],objects},{[id]:{quality:'good',value:false}},true)
 assert.equal(model.shapes.find(x=>x.id==='direct').pointId,id)
 for(const name of ['ambiguous','action','unsupported','invisible','child'])assert.equal(model.shapes.find(x=>x.id===name).pointId,'',name)
 const calls=[],dst=target();drawScene(dst,engine,model,1,value=>calls.push(value))
 const clickable=dst.children.filter(x=>x.props.hittable)
 assert.equal(clickable.length,1);clickable[0].events.tap()
 assert.deepEqual(calls,[{objectId:'direct',pointId:id}])
 const preview=target();drawScene(preview,engine,buildSceneModel({canvas:{width:100,height:100},layers:[{id:'main'}],objects},{},false),1,()=>{throw Error('static preview must not expose point actions')})
 assert.ok(preview.children.every(x=>!x.props.hittable))
})
test('ancestor opacity affects rendering and prevents clicks on fully transparent descendants',()=>{
 const id='a'.repeat(32),bound={property:'text',op:'identity',pointIds:[id],params:{}}
 const group=(id,parentId,opacity)=>({id,type:'group',layerId:'main',parentId,transform:[1,0,0,1,0,0],geometry:{},style:{opacity},bindings:[],actions:[]})
 const rect={id:'leaf',type:'rect',layerId:'main',parentId:'g2',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{opacity:0.5},bindings:[bound],actions:[]}
 const source={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[group('g1','',0.5),group('g2','g1',0.5),rect]}
 const partial=buildSceneModel(source,{},true),dst=target();drawScene(dst,engine,partial,1,()=>{})
 assert.equal(partial.shapes[0].style.opacity,0.125);assert.equal(dst.children[0].props.opacity,0.125);assert.equal(partial.shapes[0].pointId,id)
 source.objects[0].style.opacity=0
 const hidden=buildSceneModel(source,{},true),dst2=target();drawScene(dst2,engine,hidden,1,()=>{})
 assert.equal(hidden.shapes[0].style.opacity,0);assert.equal(hidden.shapes[0].pointId,'');assert.equal(dst2.children[0].props.hittable,false)
})

test('images use only resolved blob URLs and fall back to a placeholder',()=>{
 const hash='a'.repeat(64), source={...scene,objects:[{...scene.objects[3],geometry:{width:20,height:20,assetHash:hash,url:'https://example.com/image.png'}}]}
 const model=buildSceneModel(source,{},false), dst=target();drawScene(dst,engine,model,1,undefined,{[hash]:'blob:verified'})
 assert.ok(dst.children[0] instanceof Image);assert.equal(dst.children[0].props.url,'blob:verified');assert.equal(dst.children[0].props.hittable,false)
 const blocked=target();drawScene(blocked,engine,model,1,undefined,{[hash]:'https://example.com/image.png'});assert.ok(blocked.children[0] instanceof Group);assert.equal(blocked.children[0].children[1].props.text,'图片不可用')
})

test('navigation requires one exact action and trusted visibility throughout the ancestry',()=>{
 const targetId='a'.repeat(32),pointId='b'.repeat(32),action={type:'navigate',trigger:'click',targetScreenId:targetId}
 const group=(extra={})=>({id:'group',type:'group',layerId:'main',transform:[1,0,0,1,0,0],style:{},actions:[],...extra})
 const leaf=(extra={})=>({id:'leaf',type:'rect',layerId:'main',parentId:'group',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[{property:'fill',op:'identity',pointIds:[pointId],params:{}}],actions:[action],...extra})
 const make=(parent=group(),child=leaf(),layer={id:'main'})=>({canvas:{width:100,height:100},layers:[layer],objects:[parent,child]})
 const valid=buildSceneModel(make(),{},true),dst=target(),calls=[];drawScene(dst,engine,valid,1,v=>calls.push(v));dst.children[0].events.tap()
 assert.deepEqual(calls,[{objectId:'leaf',pointId,navigateTarget:targetId}])
 const blocked=[
  make(group({visible:false})),make(group(),leaf({visible:false})),make(group(),leaf(),{id:'main',visible:false}),
  make(group({visible:'false'})),make(group(),leaf({visible:'false'})),make(group(),leaf(),{id:'main',visible:'false'}),
  make(group({style:{opacity:'0'}})),make(group(),leaf({style:{opacity:'0'}})),make(group({style:{opacity:2}})),make(group({style:{opacity:0}})),
  make(group({actions:[{type:'unknown'}]})),make(group({actions:{type:'unknown'}})),
  make(group(),leaf({actions:[{...action,url:'https://example.com'}]})),make(group(),leaf({actions:[action,action]})),
  make(group(),leaf({actions:[{...action,trigger:'hover'}]})),
  make(group({bindings:[{property:'visible',op:'bool',pointIds:[pointId],params:{}}]}))
 ]
 for(const source of blocked){const shape=buildSceneModel(source,{[pointId]:{quality:'bad',value:true}},true).shapes.find(x=>x.id==='leaf');assert.ok(!shape||!shape.navigateTarget)}
 assert.equal(buildSceneModel(make(),{},false).shapes[0].navigateTarget,'')
})

test('back action is exposed only for one exact inert back action',()=>{
  const action={type:'back',trigger:'click'}
  const leaf=(extra={})=>({id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[action],...extra})
  const make=(child=leaf(),layer={id:'main'})=>({canvas:{width:100,height:100},layers:[layer],objects:[child]})
  const model=buildSceneModel(make(),{},true)
  assert.equal(model.shapes[0].backAction,true)
  const calls=[],dst=target();drawScene(dst,engine,model,1,v=>calls.push(v));dst.children[0].events.tap()
  assert.deepEqual(calls,[{objectId:'leaf',pointId:'',backAction:true}])
  for(const source of [
    make(leaf({actions:[{type:'back',trigger:'hover'}]})),
    make(leaf({actions:[{type:'back',trigger:'click',pointId:'a'.repeat(32)}]})),
    make(leaf({actions:[{type:'back',trigger:'click'},{type:'back',trigger:'dblclick'}]})),
    make(leaf({visible:false})),make(leaf(),{id:'main',visible:false}),
    make(leaf({actions:[]}))
  ]){const shape=buildSceneModel(source,{},true).shapes.find(x=>x.id==='leaf');assert.ok(!shape||!shape.backAction)}
  assert.equal(buildSceneModel(make(),{},false).shapes[0].backAction,false)
  const parent={id:'group',type:'group',layerId:'main',transform:[1,0,0,1,0,0],style:{},actions:[{type:'back',trigger:'click'}]}
  const nested={canvas:{width:100,height:100},layers:[{id:'main'}],objects:[parent,{...leaf(),parentId:'group'}]}
  assert.equal(buildSceneModel(nested,{},true).shapes.find(x=>x.id==='leaf').backAction,false)
})
test('history action is exposed only for one exact inert click action',()=>{
  const pointId='b'.repeat(32)
  const action={type:'history',trigger:'click',pointId}
  const leaf=(extra={})=>({id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[action],...extra})
  const make=(child=leaf(),layer={id:'main'})=>({canvas:{width:100,height:100},layers:[layer],objects:[child]})
  const model=buildSceneModel(make(),{},true)
  assert.equal(model.shapes[0].historyAction,true)
  const calls=[],dst=target();drawScene(dst,engine,model,1,v=>calls.push(v));dst.children[0].events.tap()
  assert.deepEqual(calls,[{objectId:'leaf',pointId:'',historyAction:true}])
  for(const source of [
    make(leaf({actions:[{type:'history',trigger:'hover',pointId}]})),
    make(leaf({actions:[{type:'history',trigger:'click',pointId,targetScreenId:'c'.repeat(32)}]})),
    make(leaf({actions:[{type:'history',trigger:'click',pointId:'nothex'}]})),
    make(leaf({actions:[{type:'history',trigger:'click',pointId},{type:'back',trigger:'dblclick'}]})),
    make(leaf({visible:false})),make(leaf(),{id:'main',visible:false}),
    make(leaf({actions:[]}))
  ]){const shape=buildSceneModel(source,{},true).shapes.find(x=>x.id==='leaf');assert.ok(!shape||!shape.historyAction)}
  assert.equal(buildSceneModel(make(),{},false).shapes[0].historyAction,false)
})
test('dblclick actions require a second tap within the window and stay scoped',()=>{
  const targetId='a'.repeat(32),pointId='b'.repeat(32)
  const dblNavigate={type:'navigate',trigger:'dblclick',targetScreenId:targetId}
  const leaf=(extra={})=>({id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[dblNavigate],...extra})
  const make=(child=leaf(),layer={id:'main'})=>({canvas:{width:100,height:100},layers:[layer],objects:[child]})
  const model=buildSceneModel(make(),{},true)
  assert.equal(model.shapes[0].dblAction.type,'navigate')
  const calls=[],dst=target();drawScene(dst,engine,model,1,v=>calls.push(v))
  dst.children[0].events.tap();assert.deepEqual(calls,[])
  dst.children[0].events.tap();assert.deepEqual(calls,[{objectId:'leaf',pointId:'',navigateTarget:targetId,navigationTrigger:'dblclick'}])
  // An unverified navigation/back pair must not expand the published target set.
  const mixed=buildSceneModel(make(leaf({actions:[{type:'back',trigger:'click'},dblNavigate]})),{},true)
  assert.equal(mixed.shapes[0].dblAction,null)
  const pair=buildSceneModel(make(leaf({actions:[{type:'popup',trigger:'click',pointId},{type:'history',trigger:'dblclick',pointId}]})),{},true)
  assert.equal(pair.shapes[0].popupAction,true)
  const mixedCalls=[],mixedDst=target();drawScene(mixedDst,engine,pair,1,v=>mixedCalls.push(v))
  mixedDst.children[0].events.tap();assert.deepEqual(mixedCalls,[])
  mixedDst.children[0].events.tap();assert.deepEqual(mixedCalls,[{objectId:'leaf',pointId,historyAction:true}])
  for(const source of [
    make(leaf({actions:[{type:'navigate',trigger:'dblclick',targetScreenId:targetId,pointId}]})),
    make(leaf({actions:[{type:'history',trigger:'dblclick'}]})),
    make(leaf({actions:[{type:'history',trigger:'dblclick',pointId:'bad'}]})),
    make(leaf({actions:[{type:'popup',trigger:'dblclick',pointId}]})),
    make(leaf({actions:[dblNavigate,dblNavigate]})),
    make(leaf({visible:false})),make(leaf(),{id:'main',visible:false})
  ]){const shape=buildSceneModel(source,{},true).shapes.find(x=>x.id==='leaf');assert.ok(!shape||!shape.dblAction)}
  assert.equal(buildSceneModel(make(),{},false).shapes[0].dblAction,null)
})
test('popup action is exposed only for one exact inert click action',()=>{
  const pointId='b'.repeat(32)
  const action={type:'popup',trigger:'click',pointId}
  const leaf=(extra={})=>({id:'leaf',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings:[],actions:[action],...extra})
  const make=(child=leaf(),layer={id:'main'})=>({canvas:{width:100,height:100},layers:[layer],objects:[child]})
  const model=buildSceneModel(make(),{},true)
  assert.equal(model.shapes[0].popupAction,true)
  const calls=[],dst=target();drawScene(dst,engine,model,1,v=>calls.push(v));dst.children[0].events.tap()
  assert.deepEqual(calls,[{objectId:'leaf',pointId:'',popupAction:true}])
  for(const source of [
    make(leaf({actions:[{type:'popup',trigger:'hover',pointId}]})),
    make(leaf({actions:[{type:'popup',trigger:'click',pointId,targetScreenId:'c'.repeat(32)}]})),
    make(leaf({actions:[{type:'popup',trigger:'click'}]})),
    make(leaf({actions:[{type:'popup',trigger:'click',pointId:'nothex'}]})),
    make(leaf({actions:[{type:'popup',trigger:'click',pointId},{type:'back',trigger:'dblclick'}]})),
    make(leaf({visible:false})),make(leaf(),{id:'main',visible:false}),
    make(leaf({actions:[]}))
  ]){const shape=buildSceneModel(source,{},true).shapes.find(x=>x.id==='leaf');assert.ok(!shape||!shape.popupAction)}
  assert.equal(buildSceneModel(make(),{},false).shapes[0].popupAction,false)
})
test('image navigation requires a verified loaded image',()=>{
 const hash='c'.repeat(64), targetId='a'.repeat(32),source={canvas:{width:10,height:10},layers:[{id:'main'}],objects:[{id:'image',type:'image',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:10,height:10,assetHash:hash},style:{},actions:[{type:'navigate',trigger:'click',targetScreenId:targetId}]}]}
 const model=buildSceneModel(source,{},true),calls=[],missing=target();drawScene(missing,engine,model,1,v=>calls.push(v));assert.equal(missing.children[0].props.hittable,false)
 const loaded=target();drawScene(loaded,engine,model,1,v=>calls.push(v),{[hash]:'blob:verified'});loaded.children[0].events.tap();assert.deepEqual(calls,[{objectId:'image',pointId:'',navigateTarget:targetId}])
})
