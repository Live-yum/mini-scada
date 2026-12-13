import {primitiveSymbol} from '../../shared/scene/model/symbolRegistry'
import {buildEditorPresetAppend,type EditorPreset} from './editorPresets'

export const NATIVE_SYMBOL_DEFINITION_VERSION=1 as const

export type NativeSymbolDefinition=EditorPreset & {
 readonly definitionVersion:typeof NATIVE_SYMBOL_DEFINITION_VERSION
 readonly parameterization?:Readonly<{tagSlot:number}>
}

export function defineNativeSymbol(preset:EditorPreset, options:{version:unknown;tagged?:boolean}):NativeSymbolDefinition {
 if(options.version!==NATIVE_SYMBOL_DEFINITION_VERSION)throw Error('Unsupported native symbol definition version')
 if(!/^[a-z][a-z0-9-]{0,63}$/.test(preset.key)||preset.kind!=='gallery'||!Array.isArray(preset.objects)||!preset.objects.length||
   preset.objects.length>64||preset.objects.some(o=>{const primitive=primitiveSymbol(o?.type);return !primitive||primitive.kind==='image'}))
  throw Error('Invalid native symbol definition')
 const probe={canvas:{width:1200,height:900},layers:[{id:'symbol-validation'}],objects:[],assets:[]}
 if(!buildEditorPresetAppend(probe,preset,'symbol-00000000'))throw Error('Native symbol geometry failed Scene validation')
 const tagSlots=options.tagged?preset.objects.flatMap((o,i)=>o.type==='text'?[i]:[]):[]
 if(options.tagged&&tagSlots.length!==1)throw Error('A tagged native symbol needs exactly one text element')
 return {...preset,definitionVersion:NATIVE_SYMBOL_DEFINITION_VERSION,
  ...(options.tagged?{parameterization:Object.freeze({tagSlot:tagSlots[0]})}:{})}
}
