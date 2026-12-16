import {test} from 'vitest'
import assert from 'node:assert/strict'
import { insertAssetImage,planAssetImageAppend } from '../src/components/editor/editorPresets'

const hash='a'.repeat(64)
const asset={hash,kind:'image',mime:'image/png'}
const id='image-'+hash.slice(0,12)
const fixture=()=>({assets:[asset],layers:[{id:'main'}],objects:[{id},{id:id+'-2'},{id:id+'-4'}]})

test('plan for a declared image appends one new object and no new asset or scene clone',()=>{
 const scene=fixture()
 const raw=JSON.stringify(scene)
 const stringify=JSON.stringify
 let newObject
 try{
  JSON.stringify=function(value,...args){assert.notEqual(value,scene,'planner must not serialize the document');return stringify(value,...args)}
  newObject=planAssetImageAppend(scene,asset)
 }finally{JSON.stringify=stringify}
 assert.equal(newObject.id,id+'-3')
 assert.equal(newObject.layerId,'main')
 assert.equal(newObject.type,'image')
 assert.equal(newObject.geometry.assetHash,hash)
 assert.equal(JSON.stringify(scene),raw)
 const standalone=insertAssetImage(scene,asset)
 assert.deepEqual(standalone.scene.objects.at(-1),newObject)
 assert.notEqual(standalone.scene.assets,scene.assets)
 assert.deepEqual(standalone.scene.assets,[asset])
})

test('resource append retains scene capacity, authoring layer and asset checks',()=>{
 assert.equal(planAssetImageAppend({...fixture(),assets:[]},asset),null)
 assert.equal(planAssetImageAppend({...fixture(),layers:[{id:'main',locked:true}]},asset),null)
 assert.equal(planAssetImageAppend({...fixture(),objects:Array.from({length:100000},()=>({}))},asset),null)
 assert.equal(planAssetImageAppend(fixture(),{...asset,mime:'image/svg+xml'}),null)
})
