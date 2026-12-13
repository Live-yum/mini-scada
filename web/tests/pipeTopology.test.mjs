import { describe, expect, it } from 'vitest'
import { createPipeTopology, indexPipeTopology, pipeRenderingChanged, reconcilePipe } from '../src/features/screens/editor/pipeTopology'
import { createEditorClipboard, pasteEditorClipboard } from '../src/features/screens/editor/editorClipboard'

const device = (id, x, y) => ({ id, type:'rect', layerId:'main', transform:[1,0,0,1,x,y], geometry:{width:40,height:40}, style:{} })
const waypoint = (x,y,verticalFirst=false,anchor) => ({point:{x,y},verticalFirst,anchor})
const make = () => createPipeTopology([
 waypoint(50,30,false,{objectId:'a',side:'right'}), waypoint(83,55,true,{objectId:'ignored',side:'top'}),
 waypoint(120,80,false,{objectId:'b',side:'left'}),
])
const absolute = patch => patch.path.geometry.points.map(({x,y})=>[x+patch.path.transform[4],y+patch.path.transform[5]])
const from = objects => id => objects[id]

describe('draft pipe attachment',()=>{
 it('persistently indexes only first and last ports, never a coincident legacy polyline or interior waypoints',()=>{
  const topology = make(), pipes=indexPipeTopology([
   {id:'p',type:'polyline',pipeTopology:topology}, {id:'ignored',type:'polyline'},
   {id:'nested',type:'polyline',parentId:'group',pipeTopology:topology},
   {id:'unknown',type:'polyline',pipeTopology:{...topology,version:2}},
   {id:'invalid',type:'polyline',pipeTopology:{...topology,end:{objectId:'b',side:'diagonal'}}},
  ])
  expect([...pipes.pipes.keys()]).toEqual(['p'])
  expect([...pipes.byDevice].map(([id,values])=>[id,[...values]])).toEqual([['a',['p']],['b',['p']]])
  expect(topology.waypoints[1].anchor).toBeUndefined()
  expect(createPipeTopology([waypoint(50,30),waypoint(120,80)])).toBeUndefined()
 })
 it('materializes move, local rotation and resize without editing the interior waypoint or bend',()=>{
  const a={...device('a',10,10),transform:[0,1,-1,0,55,12], geometry:{width:60,height:30}}
  const b=device('b',160,70)
  const patch=reconcilePipe(make(),from({a,b}))
  expect(absolute(patch)).toEqual([[40,72],[40,55],[83,55],[160,55],[160,90]])
  expect(patch.topology.waypoints[1]).toEqual({point:{x:83,y:55},verticalFirst:true})
  expect(reconcilePipe(patch.topology,from({a,b}))).toBeNull()
 })
 it('hiding a shape does not detach; delete or move into group detaches only the missing endpoint',()=>{
  const a={...device('a',10,10),visible:false}, b=device('b',120,60)
  expect(reconcilePipe(make(),from({a,b}))).toBeNull()
  expect(pipeRenderingChanged(a,{...a,visible:true})).toBe(false)
  const detached=reconcilePipe(make(),from({a,b:{...b,parentId:'group'}}))
  expect(detached.topology.start.objectId).toBe('a')
  expect(detached.topology.end).toBeUndefined()
  expect(absolute(detached).at(-1)).toEqual([120,80])
  const final=reconcilePipe(detached.topology,from({}))
  expect(final.topology).toBeUndefined()
  expect(absolute(final)[0]).toEqual([50,30])
 })
 it('collapsing two ends holds the last valid route until movement separates them',()=>{
  const t=createPipeTopology([waypoint(50,30,false,{objectId:'a',side:'right'}),waypoint(120,80,false,{objectId:'b',side:'left'})])
  const a=device('a',10,10), b=device('b',50,10)
  const collapsed=reconcilePipe(t,from({a,b}))
  expect(collapsed.path).toBeNull()
  expect(collapsed.topology.waypoints).toEqual(t.waypoints)
  expect(absolute(reconcilePipe(collapsed.topology,from({a,b:device('b',90,10)})))).toEqual([[50,30],[90,30]])
 })
 it('clipboard copies the drawn geometry, never the source device references',()=>{
  const route={id:'pipe-one',type:'polyline',layerId:'main',z:1,transform:[1,0,0,1,50,30],
   geometry:{width:70,height:50,points:[{x:0,y:0},{x:70,y:0},{x:70,y:50}]},style:{stroke:'#112233'},bindings:[],actions:[], pipeTopology:make()}
  const scene={layers:[{id:'main'}],objects:[route],assets:[]}
  const copied=createEditorClipboard(scene,['pipe-one'],'screen')
  expect(copied.ok).toBe(true)
  const pasted=pasteEditorClipboard(scene,copied.snapshot,['copy'],'screen')
  expect(pasted.ok).toBe(true)
  expect(pasted.scene.objects[0].pipeTopology).toEqual(make())
  expect(pasted.scene.objects[1].pipeTopology).toBeUndefined()
  expect(pasted.scene.objects[1].geometry).toEqual(route.geometry)
 })
})

it('direct edges preserve diagonals when the attached devices move',()=>{
 const pipeTopology={...make(),routing:'direct'}
 const topology=indexPipeTopology([{type:'polyline',id:'edge',pipeTopology}]).pipes.get('edge')
 const patch=reconcilePipe(topology,from({a:device('a',22,20),b:device('b',180,90)}))
 expect(absolute(patch)).toEqual([[62,40],[83,55],[180,110]])
 expect(patch.topology.routing).toBe('direct')
})
