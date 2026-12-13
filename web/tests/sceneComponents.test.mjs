import { test } from 'vitest'
import assert from 'node:assert/strict'
import {bezierHandlePositions, componentPointsValid, insertArrow, insertComponent, insertCurve, moveBezierPoint, sampleCubicBezier, setBezierCurve} from '../src/shared/scene/model/sceneComponents'
import {buildSceneModel} from '../src/shared/scene/model/sceneModel'

const scene=()=>({schemaVersion:1,mode:'editable',canvas:{width:800,height:600},layers:[{id:'main'}],objects:[]})

test('insertComponent adds a valve preset with supported primitives',()=>{
 const original=scene()
 const result=insertComponent(original,'valve','valve-abcdef12')
 assert.ok(result)
 assert.deepEqual(result.objectIds,['valve-abcdef12-1','valve-abcdef12-2','valve-abcdef12-3'])
 const objects=result.scene.objects
 assert.equal(objects.length,3)
 assert.equal(objects[0].type,'polyline')
 assert.equal(objects[0].geometry.closed,true)
 assert.equal(objects[1].type,'polyline')
 assert.equal(objects[2].type,'text')
 assert.equal(objects[2].geometry.text,'阀门')
 assert.ok(objects.every(object=>object.layerId==='main'))
 assert.ok(objects[0].z<objects[1].z&&objects[1].z<objects[2].z)
 assert.equal(original.objects.length,0)
})

test('insertComponent adds a pump preset',()=>{
 const result=insertComponent(scene(),'pump','pump-abcdef12')
 assert.equal(result.scene.objects[0].type,'ellipse')
 assert.equal(result.scene.objects[1].type,'polyline')
 assert.equal(result.scene.objects[2].geometry.text,'泵')
})

test('insertComponent validates kind, ids, scene and limits',()=>{
 assert.equal(insertComponent(null,'valve','valve-abcdef12'),null)
 assert.equal(insertComponent(scene(),'fan','valve-abcdef12'),null)
 assert.equal(insertComponent(scene(),'valve','bad'),null)
 assert.equal(insertComponent(scene(),'valve','valve-ABCDEF12'),null)
 const crowded={...scene(),objects:Array.from({length:9998},(_,i)=>({id:'o'+i,type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:1,height:1},style:{}}))}
 assert.equal(insertComponent(crowded,'valve','valve-abcdef12'),null)
 const duplicate={...scene(),objects:[{id:'valve-abcdef12-1',type:'rect'}]}
 assert.equal(insertComponent(duplicate,'valve','valve-abcdef12'),null)
})

test('component points stay valid for runtime and the model renders all parts',()=>{
 const valve=insertComponent(scene(),'valve','valve-abcdef12').scene
 const model=buildSceneModel(valve,{},false)
 assert.ok(model)
 assert.equal(model.shapes.length,3)
 assert.deepEqual(model.shapes.map(shape=>shape.type).sort(),['polyline','polyline','text'])
 assert.equal(model.issues.length,0)
 for(const object of valve.objects)if(object.type==='polyline')assert.equal(componentPointsValid(object.geometry.points),true)
 assert.equal(componentPointsValid(null),false)
 assert.equal(componentPointsValid([{x:0,y:0}]),false)
})

test('sampleCubicBezier returns bounded sampled points',()=>{
 const points=sampleCubicBezier({x:0,y:0},{x:0,y:100},{x:100,y:100},{x:100,y:0},4)
 assert.equal(points.length,5)
 assert.deepEqual(points[0],{x:0,y:0})
 assert.deepEqual(points[4],{x:100,y:0})
 assert.ok(points.every(point=>Number.isFinite(point.x)&&Number.isFinite(point.y)))
 for(const segments of [3,0,257,1.5,NaN])assert.equal(sampleCubicBezier({x:0,y:0},{x:0,y:1},{x:1,y:1},{x:1,y:0},segments),null)
 assert.equal(sampleCubicBezier(null,{x:0,y:1},{x:1,y:1},{x:1,y:0}),null)
 assert.equal(sampleCubicBezier({x:0,y:0},{x:Infinity,y:1},{x:1,y:1},{x:1,y:0}),null)
})

test('insertCurve and insertArrow add supported polylines',()=>{
 const curve=insertCurve(scene(),'curve-abcdef12')
 assert.ok(curve)
 assert.equal(curve.scene.objects.length,1)
 assert.equal(curve.scene.objects[0].type,'polyline')
 assert.ok(curve.scene.objects[0].geometry.points.length>10)
 const arrow=insertArrow(scene(),'arrow-abcdef12')
 assert.equal(arrow.scene.objects.length,2)
 assert.equal(arrow.scene.objects[0].type,'polyline')
 assert.equal(arrow.scene.objects[1].geometry.closed,true)
 assert.equal(insertCurve(scene(),'bad'),null)
 assert.equal(insertArrow(null,'arrow-abcdef12'),null)
 const model=buildSceneModel(curve.scene,{},false)
 assert.equal(model.shapes.length,1)
 assert.equal(model.issues.length,0)
 const arrowModel=buildSceneModel(arrow.scene,{},false)
 assert.equal(arrowModel.shapes.length,2)
 assert.equal(arrowModel.issues.length,0)
})


test('insertCurve keeps bezier metadata and setBezierCurve re-samples it',()=>{
 const curve=insertCurve(scene(),'curve-abcdef12').scene.objects[0]
 assert.equal(curve.geometry.bezier.segments,16)
 assert.equal(curve.geometry.points.length,17)
 const bezier={start:{x:0,y:0},control1:{x:0,y:100},control2:{x:100,y:100},end:{x:100,y:0},segments:8}
 const updated=setBezierCurve(curve,JSON.stringify(bezier))
 assert.ok(updated)
 assert.equal(updated.geometry.points.length,9)
 assert.deepEqual(updated.geometry.points[0],{x:0,y:0})
 assert.deepEqual(updated.geometry.points[8],{x:100,y:0})
 assert.deepEqual(updated.geometry.bezier.bezier??null,null)
 assert.deepEqual(updated.geometry.bezier,bezier)
 assert.equal(curve.geometry.points.length,17)
 assert.equal(setBezierCurve(curve,{...bezier,segments:undefined}).geometry.points.length,17)
 for(const bad of ['', 'no-json', '[]', JSON.stringify({start:{x:0,y:0},control1:{x:0,y:1},control2:{x:1,y:1}}), JSON.stringify({...bezier,segments:3}), JSON.stringify({...bezier,control1:{x:0,y:'1'}})])assert.equal(setBezierCurve(curve,bad),null)
 assert.equal(setBezierCurve(null,bezier),null)
})


test('bezier handles follow rotation and drag control points locally',()=>{
 const curve=insertCurve(scene(),'curve-abcdef12').scene.objects[0]
 const handles=bezierHandlePositions(curve)
 assert.deepEqual(handles.map(h=>h.key),['start','control1','control2','end'])
 assert.deepEqual(handles[0],{key:'start',x:40,y:120})
 assert.deepEqual(handles[1],{key:'control1',x:100,y:40})
 const rotated={...curve,transform:[0,1,-1,0,85,-5]}
 assert.deepEqual(bezierHandlePositions(rotated)[0],{key:'start',x:45,y:-5})
 const moved=moveBezierPoint(curve,'control1',100,40)
 assert.ok(moved)
 assert.deepEqual(moved.geometry.bezier.control1,{x:60,y:-40})
 const dragged=moveBezierPoint(curve,'control1',110,50)
 assert.deepEqual(dragged.geometry.bezier.control1,{x:70,y:-30})
 assert.equal(dragged.geometry.points.length,17)
 assert.equal(curve.geometry.bezier.control1.x,60)
 const rotatedMoved=moveBezierPoint(rotated,'start',45,-5)
 assert.deepEqual(rotatedMoved.geometry.bezier.start,{x:0,y:40})
 assert.equal(moveBezierPoint(curve,'control3',0,0),null)
 assert.equal(moveBezierPoint(curve,'start',NaN,0),null)
 assert.equal(moveBezierPoint(null,'start',0,0),null)
 assert.equal(bezierHandlePositions({...curve,geometry:{width:1,height:1}}),null)
})

