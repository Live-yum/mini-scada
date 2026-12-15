import {EDITOR_CLIPBOARD_FORMAT,createEditorClipboard,planEditorClipboardPaste} from './editorClipboard'
import {validMatrix} from '../../../shared/scene/model/sceneMatrix'
import type {SceneRecord} from './editorSceneModel'

export type ComponentTemplateItem={id:string;name:string;objectCount:number;version:string;archived:boolean}
export type ComponentTemplateDocument={schemaVersion:1;objects:SceneRecord[]}
export type ComponentTemplateDetail=ComponentTemplateItem&{document:ComponentTemplateDocument}
export type ComponentTemplatePage={items:ComponentTemplateItem[];nextAfterId:string}

const kinds=new Set(['rect','ellipse','text','polyline'])
const geometryKeys=new Set(['width','height','text','points','closed'])
const styleKeys=new Set(['fill','stroke','strokeWidth','opacity','radius','fontSize','fontFamily','fontWeight','textAlign','textVAlign','textWrap','fontStyle','textLineHeight','dashPattern'])
const isRecord=(x:unknown):x is SceneRecord=>!!x&&typeof x==='object'&&!Array.isArray(x)
type Failure={ok:false;error:string}

function validKeys(object:SceneRecord,keys:Set<string>){return Object.keys(object).every(key=>keys.has(key))}

function detachObject(row:SceneRecord):SceneRecord|null{
  if(!kinds.has(String(row.type))||!validMatrix(row.transform)||!isRecord(row.geometry)||!isRecord(row.style)||
    !validKeys(row.geometry,geometryKeys)||!validKeys(row.style,styleKeys)||row.visible===false||
    (row.bindings!=null&&(!Array.isArray(row.bindings)||row.bindings.length>0))||
    (row.actions!=null&&(!Array.isArray(row.actions)||row.actions.length>0)))return null
  const out:SceneRecord={type:row.type,transform:[...row.transform],geometry:{...row.geometry},style:{...row.style}}
  if(typeof row.name==='string'&&row.name)out.name=row.name
  if(Array.isArray(row.pivot))out.pivot=[...row.pivot]
  return out
}

export function captureComponentTemplate(scene:unknown,ids:string[],screenId?:string):
 {ok:true;document:ComponentTemplateDocument}|Failure{
  if(ids.length>50)return {ok:false,error:'每份模板最多保存 50 个图元'}
  const selected=new Set(ids)
  // Unlike ordinary clipboard copies, a project template must not lose a
  // connected-pipe relationship silently or reinterpret any bound symbol.
  if(isRecord(scene)&&Array.isArray(scene.objects)&&scene.objects.some(obj=>isRecord(obj)&&selected.has(String(obj.id))&&('pipeTopology' in obj)&&obj.pipeTopology)){
    return {ok:false,error:'已连接的管线不能保存为静态模板，请先选用独立管线'}
  }
  const snapshot=createEditorClipboard(scene,ids,screenId)
  if(!snapshot.ok)return snapshot
  const records=(JSON.parse(snapshot.snapshot) as {objects:SceneRecord[]}).objects
  const objects=records.map(detachObject)
  if(objects.some(o=>!o))return {ok:false,error:'模板暂只支持可编辑静态矢量，选区含图片或未支持的样式'}
  const rows=objects as SceneRecord[]
  const x=Math.min(...rows.map(o=>(o.transform as number[])[4])),y=Math.min(...rows.map(o=>(o.transform as number[])[5]))
  for(const row of rows){(row.transform as number[])[4]-=x;(row.transform as number[])[5]-=y}
  return {ok:true,document:{schemaVersion:1,objects:rows}}
}

export function planReusableTemplateInsert(scene:unknown,doc:unknown,allocate:(n:number)=>string[]){
  if(!isRecord(doc)||doc.schemaVersion!==1||!Array.isArray(doc.objects)||!doc.objects.length||doc.objects.length>50){
    return {ok:false,error:'模板版本或图元结构无效'} as const
  }
  const objects:SceneRecord[]=[]
  for(const [index,row] of doc.objects.entries()){
    const object=isRecord(row)?detachObject(row):null
    if(!object)return {ok:false,error:'模板含不受支持的图元'} as const
    objects.push({...object,id:'template-'+index,layerId:'library'})
  }
  const clipboard=JSON.stringify({format:EDITOR_CLIPBOARD_FORMAT,screenId:'',objects})
  return planEditorClipboardPaste(scene,clipboard,allocate,'',40)
}

// Instance overrides only exist while inserting. They are not template fields,
// object paths, expressions, bindings or permissions. Copy before writing.
export type StaticOverrides={opacity?:number;fill?:string;text?:string;bold?:boolean}
const parameterNames=new Set(['opacity','fill','text','bold'])
const parameterColour=/^(?:#(?:[\da-fA-F]{3,4}|[\da-fA-F]{6}|[\da-fA-F]{8})|transparent|none|black|white)$/

export function configureStaticInstance(doc:ComponentTemplateDocument,index:number,patch:StaticOverrides):
 {ok:true;document:ComponentTemplateDocument}|Failure{
  if(!isRecord(doc)||doc.schemaVersion!==1||!Array.isArray(doc.objects)||doc.objects.length>50||
     !Number.isInteger(index)||index<0||index>=doc.objects.length||
     !isRecord(patch)||!validKeys(patch,parameterNames)){
    return {ok:false,error:'模板图元或参数无效'}
  }
  const objects:SceneRecord[]=[]
  for(const row of doc.objects){
    const copy=isRecord(row)&&!row.pipeTopology?detachObject(row):null
    if(!copy)return {ok:false,error:'仅支持独立的静态图元'}
    objects.push(copy)
  }
  const target=objects[index]
  const style=target.style as SceneRecord,geometry=target.geometry as SceneRecord
  if(Object.hasOwn(patch,'opacity')){
    if(typeof patch.opacity!=='number'||!Number.isFinite(patch.opacity)||patch.opacity<0||patch.opacity>1){
      return {ok:false,error:'不透明度应为 0 到 1 的数字'}
    }
    style.opacity=patch.opacity
  }
  if(Object.hasOwn(patch,'fill')){
    if(typeof patch.fill!=='string'||!parameterColour.test(patch.fill))return {ok:false,error:'请使用十六进制颜色、transparent、none、black 或 white'}
    style.fill=patch.fill
  }
  if((Object.hasOwn(patch,'text')||Object.hasOwn(patch,'bold'))&&target.type!=='text'){
    return {ok:false,error:'只有文字图元可以设置文字或粗体'}
  }
  if(Object.hasOwn(patch,'text')){
    if(typeof patch.text!=='string'||[...patch.text].length>2048||/[\p{Cc}\p{Cf}\p{Cs}]/u.test(patch.text.replace(/[\t\n]/g,''))){
      return {ok:false,error:'文字最多 2048 个字符，不能含隐藏控制字符'}
    }
    geometry.text=patch.text
  }
  if(Object.hasOwn(patch,'bold')){
    if(typeof patch.bold!=='boolean')return {ok:false,error:'粗体参数必须是布尔值'}
    style.fontWeight=patch.bold?'bold':'normal'
  }
  return {ok:true,document:{schemaVersion:1,objects}}
}
