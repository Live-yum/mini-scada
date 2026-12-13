import {expect,test} from 'vitest'
import {catalogTemplates,configureCatalogTemplate} from '../src/components/editor/catalogTemplates'
import {buildEditorPresetAppend} from '../src/components/editor/editorPresets'

test('parameterized symbols scale points, size and paint while leaving the catalog intact',()=>{
 expect(catalogTemplates).toHaveLength(12)
 const before=catalogTemplates.find(item=>item.key==='fan')
 const filled=configureCatalogTemplate('fan','FAN-201 北侧','150')
 expect(filled.ok).toBe(true)
 const output=filled.item.objects
 const idx=output.findIndex(item=>item.type==='text')
 expect(output[idx].text).toBe('FAN-201 北侧')
 expect(output[idx].style.fontSize).toBe(Math.round(before.objects[idx].style.fontSize*1.5))
 expect(output[2].width).toBe(before.objects[2].width*1.5)
 expect(output[3].points[1]).toEqual({x:before.objects[3].points[1].x*1.5,y:before.objects[3].points[1].y*1.5})
 expect(before.objects[idx].text).toBe('FAN-101')
 const scene={objects:[],layers:[{id:'main',visible:true}]}
 const inserted=buildEditorPresetAppend(scene,filled.item,'gallery-abcdef01')
 expect(inserted).toHaveLength(output.length)
 expect(inserted.every(o=>o.bindings.length===0&&o.actions.length===0)).toBe(true)
})

test('rejects unsupported templates, invalid numbers and hidden directional text',()=>{
 for(const [key,tag,scale] of [
  ['not-a-template','TAG','100'],['elbow','','100'],['tank','X','024'],['tank','X','301'],['tank','X','1e2'],
  ['tank','X\u202E','100'],['tank','A'.repeat(33),'100']
 ]) expect(configureCatalogTemplate(key,tag,scale).ok).toBe(false)
 const standard=configureCatalogTemplate('pump','','100')
 expect(standard.item.objects.at(-1).text).toBe('P-101')
 expect(configureCatalogTemplate('pump','P-2',150).ok).toBe(true)
 expect(configureCatalogTemplate('pump','P-2',900).ok).toBe(false)
})

test('fan rotor is one closed native part with a centered pivot at every template scale',()=>{
 for(const scale of ['100','175']){
  const {item}=configureCatalogTemplate('fan','fan-locked-geometry',scale)
  const objects=buildEditorPresetAppend({objects:[],layers:[{id:'main'}]},item,'gallery-abcdef01')
  const rotors=objects.filter(o=>o.name==='风机叶轮')
  expect(rotors).toHaveLength(1)
  const rotor=rotors[0]
  expect(rotor.type).toBe('polyline')
  expect(rotor.geometry.closed).toBe(true)
  expect(rotor.geometry.width).toBe(rotor.geometry.height)
  expect(rotor.geometry.points).toHaveLength(28)
  const factor=Number(scale)/100
  const box=rotor.geometry.width/2
  expect(rotor.transform[4]+box).toBeCloseTo(80+66*factor)
  expect(rotor.transform[5]+box).toBeCloseTo(80+45*factor)
 }
})
