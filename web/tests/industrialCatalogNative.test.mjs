import { expect,it } from 'vitest'
import { industrialCatalog,catalogPreviewBox } from '../src/components/editor/industrialCatalog'
import { insertEditorPreset } from '../src/components/editor/editorPresets'

it('inserts all HVAC and electrical equipment as safe native editable draft objects',()=>{
 const items=industrialCatalog.filter(x=>x.category==='hvac'||x.category==='power')
 expect(items.map(x=>x.key)).toEqual(['fan','damper','cooling-tower','switchgear','transformer','circuit-breaker'])
 for(const item of items){
  const source={schemaVersion:1,canvas:{width:640,height:480},layers:[{id:'locked',locked:true},{id:'main'}],assets:[],objects:[]}
  expect(catalogPreviewBox(item.objects).split(' ').map(Number).every(Number.isFinite)).toBe(true)
  const inserted=insertEditorPreset(source,item,'catalog-abcdef01')
  expect(inserted).toBeTruthy()
  expect(source.objects).toEqual([])
  expect(inserted.scene.objects.length).toBe(item.objects.length)
  expect(inserted.scene.objects.every(o=>o.layerId==='main'&&o.bindings.length===0&&o.actions.length===0&&['rect','ellipse','polyline','text'].includes(o.type))).toBe(true)
 }
})
