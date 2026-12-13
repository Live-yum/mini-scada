import { test } from 'vitest'
import assert from 'node:assert/strict'
import {insertImageObject} from '../src/features/screens/editor/sceneImageInsert'

const hash='a'.repeat(64)
const meta={hash,mime:'image/png',size:1234,width:320,height:200}
const scene=()=>({schemaVersion:1,canvas:{width:800,height:600},layers:[{id:'main'},{id:'overlay'}],assets:[],objects:[]})

test('insertImageObject appends an image object and asset entry',()=>{
 const original=scene()
 const result=insertImageObject(original,meta)
 assert.ok(result)
 assert.equal(result.objectId,'image-'+hash.slice(0,12))
 assert.equal(result.scene.objects.length,1)
 assert.equal(result.scene.objects[0].type,'image')
 assert.equal(result.scene.objects[0].layerId,'main')
 assert.deepEqual(result.scene.objects[0].geometry,{assetHash:hash,width:320,height:200})
 assert.deepEqual(result.scene.objects[0].transform,[1,0,0,1,30,30])
 assert.deepEqual(result.scene.assets,[{hash,mime:'image/png',kind:'image'}])
 assert.equal(original.objects.length,0)
 assert.equal(original.assets.length,0)
 assert.equal(insertImageObject(original,meta,'overlay').scene.objects[0].layerId,'overlay')
})

test('insertImageObject reuses one asset and keeps ids unique',()=>{
 const first=insertImageObject(scene(),meta)
 const second=insertImageObject(first.scene,meta)
 assert.equal(second.scene.assets.length,1)
 assert.notEqual(second.objectId,first.objectId)
 assert.equal(second.scene.objects[0].id,'image-'+hash.slice(0,12))
 assert.match(second.objectId,/^image-[0-9a-f]{12}-2$/)
})

test('insertImageObject rejects invalid image metadata',()=>{
 for(const bad of [null,{},{hash:'xyz',mime:'image/png',size:1,width:10,height:10},{hash,mime:'image/svg+xml',size:1,width:10,height:10},{hash,mime:'image/png',size:0,width:10,height:10},{hash,mime:'image/png',size:1,width:0,height:10},{hash,mime:'image/png',size:1,width:10.5,height:10},{hash,mime:'image/png',size:1,width:5000,height:5000}]){
  assert.equal(insertImageObject(scene(),bad),null)
 }
})

test('insertImageObject rejects invalid scenes and conflicting assets',()=>{
 assert.equal(insertImageObject(null,meta),null)
 assert.equal(insertImageObject({objects:[],layers:[]},meta),null)
 assert.equal(insertImageObject({layers:[{id:'main'}]},meta),null)
 const many={...scene(),assets:Array.from({length:33},(_,i)=>({hash:String(i).padStart(64,'0'),mime:'image/png',kind:'image'}))}
 assert.equal(insertImageObject(many,meta),null)
 const conflict={...scene(),assets:[{hash,mime:'image/jpeg',kind:'image'}]}
 assert.equal(insertImageObject(conflict,meta),null)
 const collision={...scene(),objects:[{id:'image-'+hash.slice(0,12),type:'rect'}]}
 assert.equal(insertImageObject(collision,meta).objectId,'image-'+hash.slice(0,12)+'-2')
})
