import {test} from 'vitest'
import assert from 'node:assert/strict'
import {defineNativeSymbol} from '../src/components/editor/staticSymbolDefinition'
import {industrialCatalog} from '../src/components/editor/industrialCatalog'
import {catalogTemplates,configureCatalogTemplate} from '../src/components/editor/catalogTemplates'

const base={key:'indicator-extra',label:'示意',kind:'gallery',glyph:'',objects:[{type:'rect',width:10,height:2},{type:'text',text:'TAG-1',width:22,height:8}]}
test('configure capability is declared with the checked-in symbol, and unknown versions are rejected',()=>{
 const definition=defineNativeSymbol(base,{version:1,tagged:true})
 assert.deepEqual(definition.parameterization,{tagSlot:1})
 assert.ok(Object.isFrozen(definition.parameterization))
 assert.deepEqual(catalogTemplates.map(item=>item.key),industrialCatalog.filter(item=>item.parameterization).map(item=>item.key))
 const result=configureCatalogTemplate('fan','FAN-20','100',1)
 assert.ok(result.ok)
 assert.equal(result.item.objects[result.item.parameterization.tagSlot].text,'FAN-20')
 assert.equal(configureCatalogTemplate('fan','FAN-20','100',2).ok,false)
 assert.throws(()=>defineNativeSymbol(base,{version:2,tagged:true}),/Unsupported/)
})

test('arbitrary primitives and missing tag slots cannot enter the static registry',()=>{
 assert.throws(()=>defineNativeSymbol({...base,objects:[{type:'script',source:'never executed'}]},{version:1}),/Invalid/)
 assert.throws(()=>defineNativeSymbol({...base,objects:[base.objects[0]]},{version:1,tagged:true}),/one text element/)
 assert.throws(()=>defineNativeSymbol({...base,objects:[...base.objects,base.objects[1]]},{version:1,tagged:true}),/one text element/)
})
