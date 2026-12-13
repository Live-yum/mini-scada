import {test,expect} from 'vitest'
import {buildSceneModel,viewportSlots} from '../src/shared/scene/model/sceneModel'
import {rasterWindow} from '../src/shared/scene/model/sceneViewport'

const scene=(objects)=>({canvas:{width:50000,height:50000},layers:[{id:'main'},{id:'hidden',visible:false}],objects})
const rect=(id,extra={})=>({id,type:'rect',layerId:'main',geometry:{width:40,height:30},transform:[1,0,0,1,49900,49300],...extra})
test('发布取景排除隐藏图层与隐藏父级，复用静态图元边界',()=>{
 const drawing=scene([rect('a'),rect('b',{layerId:'hidden',transform:[1,0,0,1,0,0]}),
   rect('hidden',{type:'group',visible:false}),rect('child',{parentId:'hidden'})])
 const model=buildSceneModel(drawing)
 expect(model.contentBounds).toEqual({x:49900,y:49300,width:40,height:30})
 expect(buildSceneModel(drawing,{},true,[]).contentBounds).toBe(model.contentBounds)
 expect(buildSceneModel(scene([])).contentBounds).toBeNull()
})
test('嵌套旋转、负坐标、折线与描边按世界坐标计算',()=>{
 const drawing=scene([rect('group',{type:'group',transform:[0,1,-1,0,0,100]}),
  rect('child',{parentId:'group',transform:[1,0,0,1,10,20]}),
  rect('line',{type:'polyline',transform:[1,0,0,1,0,0],geometry:{points:[{x:-90,y:80},{x:20,y:10}]},style:{stroke:'#456789',strokeWidth:4}})])
 expect(buildSceneModel(drawing).contentBounds).toEqual({x:-92,y:8,width:114,height:142})
})
test('50000 工作区滚动至右下角时仅渲染视口和缓冲带',()=>{
 const window=rasterWindow(50000,50000,1000,700,49000,49300)
 expect(window.x+window.width).toBe(50000)
 expect(window.y+window.height).toBe(50000)
 expect(window.width*window.height).toBeLessThan(4000000)
 expect(buildSceneModel({...scene([]),canvas:{width:50001,height:10}})).toBeNull()
})

test('published bounds cover position ranges and rotation without following live values',()=>{
 const pointIds=['a'.repeat(32)]
 const ranges=[{min:0,max:1,dx:-25,dy:50},{min:1,max:2,dx:5,dy:-10}]
 const moving=rect('a',{bindings:[{property:'position',op:'mapRange',pointIds,params:{ranges}}]})
 expect(buildSceneModel(scene([moving])).contentBounds).toEqual({x:49875,y:49290,width:70,height:90})
 const rotor=rect('b',{type:'polyline',pivot:[0.5,0.5],bindings:[{property:'spin',op:'bool',pointIds}],
  geometry:{width:40,height:30,closed:true,points:[{x:0,y:0},{x:40,y:0},{x:40,y:30}]}})
 expect(buildSceneModel(scene([rotor])).contentBounds).toEqual({x:49895,y:49290,width:50,height:50})
})

test('a sliding raster covers every viewport edge and avoids reallocating during pans',()=>{
 for(const size of [4096,50000,200000]){
  const view=[1920,1080]
  for(const scroll of [-120,0,127,128,255,256,1765.5,size-1920,size-1080,size]){
   const {width,height,x,y}=rasterWindow(size,size,...view,scroll,scroll)
   expect(width*height).toBeLessThan(3_400_000)
   expect([width,height]).toEqual([2304,1464])
   for(const [start,length,visible] of [[x,width,view[0]],[y,height,view[1]]]){
    expect(start).toBeGreaterThanOrEqual(0)
    expect(start).toBeLessThanOrEqual(Math.max(0,scroll))
    expect(start+length).toBeGreaterThanOrEqual(Math.min(size,scroll+visible))
    expect(start+length).toBeLessThanOrEqual(size)
   }
  }
 }
})

test('viewport retains stacking order, crossing lines and motion ranges across samples',()=>{
 const id='a'.repeat(32)
 const drawing=scene([rect('near',{z:2,transform:[1,0,0,1,50,50]}),
  rect('line',{type:'polyline',z:1,transform:[1,0,0,1,0,0],geometry:{points:[{x:-150,y:20},{x:550,y:20}]}}),
  rect('far'),rect('moving',{z:3,transform:[1,0,0,1,400,0],
   bindings:[{property:'position',op:'mapRange',pointIds:[id],params:{ranges:[{min:0,max:1,dx:-380,dy:0}]}}]})])
 const view={x:0,y:0,width:100,height:100}
 const initial=buildSceneModel(drawing)
 const next=buildSceneModel(drawing,{[id]:{quality:'good',value:0}},true,[id])
 for(const model of [initial,next]){
  expect([...viewportSlots(model,view).keys()]).toEqual(['line','near','moving'])
  expect([...viewportSlots(model,{...view,x:49900,y:49300}).keys()]).toEqual(['far'])
 }
 expect(next.shapes[viewportSlots(next,view).get('moving')].matrix[4]).toBe(20)
 expect(viewportSlots(buildSceneModel(scene([rect('dup'),rect('dup')])),view)).toBeNull()
})
test('dense displays preserve native pixels with a smaller overscan area',()=>{
 const window=rasterWindow(50000,50000,1920,1080,48080,48920,2)
 expect(window).toEqual({width:2112,height:1272,x:47888,y:48728})
})
