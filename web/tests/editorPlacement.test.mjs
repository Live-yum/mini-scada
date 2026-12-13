import { test } from 'vitest'
import assert from 'node:assert/strict'
import { preparePlacement, placeItems } from '../src/features/screens/editor/editorPlacement'

const item=(x,y)=>({transform:[1,0,0,1,x,y],geometry:{width:40,height:20}})

test('reverse and constrained placement scale relative positions without changing the source',()=>{
  const source=[item(10,20),item(70,40)]
  const plan=preparePlacement('component',source)
  const [first,second]=placeItems(plan,{x:300,y:180},{x:100,y:120},true)
  assert.deepEqual(first.transform.slice(4),[100,100])
  assert.deepEqual(second.transform.slice(4),[220,140])
  assert.deepEqual(second.geometry,{width:80,height:40})
  assert.deepEqual(source,[item(10,20),item(70,40)])
  assert.deepEqual(placeItems(plan,{x:25,y:45}),[item(25,45),item(85,65)])
})

test('a line keeps its endpoints when dragged up and left and Shift constrains the dominant axis',()=>{
  const plan=preparePlacement('polyline',[item(0,0)])
  const start={x:90,y:70}, end={x:50,y:60}
  const [line]=placeItems(plan,start,end)
  assert.deepEqual(line.geometry.points,[{x:40,y:10},{x:0,y:0}])
  assert.deepEqual(line.transform.slice(4),[50,60])
  const [horizontal]=placeItems(plan,start,end,true)
  assert.deepEqual(horizontal.geometry.points,[{x:40,y:0},{x:0,y:0}])
  assert.equal(horizontal.geometry.height,1)
})

test('negative placement keeps world coordinates and leaves source transforms intact',()=>{
 const source=[item(10,20),item(70,40)]
 const plan=preparePlacement('component',source)
 const placed=placeItems(plan,{x:-30000,y:-17500})
 assert.deepEqual(placed.map(o=>o.transform.slice(4)),[[-30000,-17500],[-29940,-17480]])
 assert.deepEqual(source.map(o=>o.transform.slice(4)),[[10,20],[70,40]])
})
