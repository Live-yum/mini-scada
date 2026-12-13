import { industrialCatalog, type CatalogCategory } from './industrialCatalog'
import type { EditorPresetPrimitive } from './editorPresets'
import {NATIVE_SYMBOL_DEFINITION_VERSION,type NativeSymbolDefinition} from './staticSymbolDefinition'

type CatalogTemplate=NativeSymbolDefinition & {category:CatalogCategory;meta:string;parameterization:Readonly<{tagSlot:number}>}
export const catalogTemplates=industrialCatalog.filter((item):item is CatalogTemplate=>
 'objects' in item&&item.parameterization!==undefined)
const templates = new Map(catalogTemplates.map(item=>[item.key,item]))

type TemplateResult =
  | { ok: true; item: CatalogTemplate }
  | { ok: false; error: string }

function scalePrimitive(source: EditorPresetPrimitive, scale: number, tag: string): EditorPresetPrimitive {
  const result: EditorPresetPrimitive = { ...source, style: { ...source.style } }
  for (const property of ['x','y','width','height'] as const) {
    const value=source[property]
    if(value!==undefined)result[property]=value*scale
  }
  if(source.points)result.points=source.points.map(({x,y})=>({x:x*scale,y:y*scale}))
  if(typeof source.style?.strokeWidth==='number')result.style!.strokeWidth=source.style.strokeWidth*scale
  if(typeof source.style?.fontSize==='number')result.style!.fontSize=Math.max(1,Math.round(source.style.fontSize*scale))
  if(source.type==='text'&&tag){
    result.text=tag
    const fontSize=typeof result.style?.fontSize==='number'?result.style.fontSize:14
    result.width=Math.max(result.width??0,Math.ceil(Array.from(tag).length*fontSize*1.05))
  }
  return result
}

// Only checked-in symbols and their declared single label enter this path.
// The output remains native picture primitives, with no persistent settings,
// new Scene type, device command or hidden point binding.
export function configureCatalogTemplate(key:string,tagInput:string,percentInput:string|number,version:unknown=NATIVE_SYMBOL_DEFINITION_VERSION):TemplateResult {
  if(version!==NATIVE_SYMBOL_DEFINITION_VERSION)return {ok:false,error:'该工业组件版本不受支持'}
  const template=templates.get(key)
  if(!template)return {ok:false,error:'请选择有位号的工业组件'}
  const percentText=typeof percentInput==='number'?String(percentInput):percentInput.trim()
  const scalePercent=Number(percentText)
  if(!/^\d{1,3}$/.test(percentText)||scalePercent<25||scalePercent>300)
    return {ok:false,error:'比例必须是 25 至 300 的整数'}
  const tag=tagInput.trim()
  if(Array.from(tag).length>32||!/^[\p{L}\p{N} _.\/()-]*$/u.test(tag))
    return {ok:false,error:'位号最多 32 个字符，只可用字母、数字、空格、短横线、下划线、点、斜杠和括号'}
  return {ok:true,item:{...template,objects:template.objects.map((o,i)=>scalePrimitive(o,scalePercent/100,i===template.parameterization.tagSlot?tag:''))}}
}
