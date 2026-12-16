import {test,expect} from 'vitest'
import {encodeDraftInSlices,shouldEncodeDraftInSlices} from '../src/features/screens/screensDraftBody'

test('chunked draft envelope preserves versions, object order and Unicode encoding',async()=>{
 const plain={schemaVersion:1,emoji:'🧪监控',style:{fill:'#fe0404'},objects:Array.from({length:1025},(_,i)=>i%17===0?null:
  {id:'对象_'+i,value:i+.123,text:'冷柜 \\ " ^ \uD83D \uDE00',nested:{flags:[true,false,null]}}),layers:[{id:'main'}],extra:undefined,assets:[]}
 const payload=await encodeDraftInSlices(1031,plain)
 const received=await payload.text()
 expect(payload.type).toBe('application/json')
 expect(payload.size).toBe(Buffer.byteLength(received))
 expect(JSON.parse(received)).toEqual(JSON.parse(JSON.stringify({expectedVersion:1031,scene:plain})))
 expect(JSON.parse(received).scene.objects.at(-1)).toEqual(plain.objects.at(-1))
})
test('only valid-sized large visual drafts take the sliced path',()=>{
 expect(shouldEncodeDraftInSlices({objects:Array(9999)})).toBe(false)
 expect(shouldEncodeDraftInSlices({objects:Array(10000)})).toBe(true)
 expect(shouldEncodeDraftInSlices({objects:Array(100000)})).toBe(true)
 expect(shouldEncodeDraftInSlices({objects:Array(100001)})).toBe(false)
 expect(shouldEncodeDraftInSlices({objects:{length:100000}})).toBe(false)
})
