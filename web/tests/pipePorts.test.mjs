import {describe,expect,it} from 'vitest'
import {buildPipePortIndex} from '../src/features/screens/editor/pipePorts'

const shape=(id,extra={})=>({id,type:'rect',layerId:'main',geometry:{width:80,height:40},transform:[1,0,0,1,100,50],...extra})
const scene=(objects)=>({layers:[{id:'main'},{id:'hidden',visible:false}],objects})

describe('pipe placement port index',()=>{
 it('calculates a rotated local port and holds screen-pixel tolerance under non-uniform scale',()=>{
   const index=buildPipePortIndex(scene([shape('rot',{transform:[0,1,-1,0,100,50],locked:true})]))
   expect(index.nearest({x:102,y:90},2,1)).toEqual({objectId:'rot',side:'top',x:100,y:90})
   expect(index.nearest({x:107,y:90},2,1)).toBeNull()
   expect(index.nearest({x:107,y:90},1,1)).toEqual({objectId:'rot',side:'top',x:100,y:90})
   expect(index.nearest({x:100,y:90},0,1)).toBeNull()
 })
 it('ignores nested, hidden, invalid, or unsupported geometry',()=>{
   const index=buildPipePortIndex(scene([shape('hidden',{visible:false}),shape('nested',{parentId:'group'}),
     shape('wrong-layer',{layerId:'hidden'}),shape('unknown',{type:'symbol'}),
     shape('bad',{transform:[1,1,1,1,0,0]}),shape('zero',{geometry:{width:0,height:40}})]))
   for(const point of [{x:140,y:50},{x:0,y:0},{x:1e8,y:0}]) expect(index.nearest(point,1,1)).toBeNull()
 })
})
