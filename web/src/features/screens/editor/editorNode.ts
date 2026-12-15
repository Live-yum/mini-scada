import { importedTextOffset, polygonFill } from '../../../shared/scene/model/importedPaint'
import { primitiveSymbol, type PrimitiveKind } from '../../../shared/scene/model/symbolRegistry'
import { textHorizontalScale, textTopAnchorOffset, textHorizontalAnchorOffset } from '../../../shared/scene/model/textLayout'
import { objectDisplayable, objectDisplayBox, objectEditable, objectWorldMatrix, parentChain } from './editorCapabilities'
import { editorPaintOptions, editorPolylineOptions, editorTextOptions } from './editorShapePresentation'
import { num, record, type SceneRecord } from './editorSceneModel'

type NodeKind = PrimitiveKind | 'missing' | 'pipe'
type Transform = {a:number; b:number; c:number; d:number; e:number; f:number}
export interface EditorNodeSpec {
  kind: NodeKind
  props: Record<string, unknown>
  matrix?: Transform
  faint: boolean
}

// Native rect/ellipse/image rotation is around the constructor's origin,
// not necessarily the center described by a display box. Keep the exact
// world matrix for leaves under a rotated/scaled group (including the hit box).
export function editorAffineLeafFrame(scene:SceneRecord,object:SceneRecord,chain=parentChain(scene,object).chain){
 const kind=primitiveSymbol(object.type)?.kind
 if(kind!=='rect'&&kind!=='ellipse'&&kind!=='image')return null
 if(!chain.some(parent=>{
   const m=parent.transform
   return Array.isArray(m)&&(m[0]!==1||m[1]!==0||m[2]!==0||m[3]!==1)
 }))return null
 const world=objectWorldMatrix(scene,object)
 if(!world)return null
 const geometry=record(object.geometry),[a,b,c,d,x,y]=world
 const width=Math.max(1,num(geometry.width,kind==='image'?0:120))
 const height=Math.max(1,num(geometry.height,kind==='image'?0:60))
 return {props:{x,y,width,height,rotation:0},matrix:{a,b,c,d,e:x,f:y}}
}

// Creation and updates use the same bounded properties. No renderer, listeners
// or selection state is stored on the document.
export function editorNodeSpec(scene: SceneRecord, object: SceneRecord, assetURL: (hash: unknown) => string): EditorNodeSpec | null {
  if (!objectDisplayable(scene, object)) return null
  const box = objectDisplayBox(scene, object)
  if (!box) return null
  const chain = parentChain(scene, object).chain
  const faint = object.visible === false || chain.some(parent => parent.visible === false)
  const g = record(object.geometry), style = record(object.style)
  const paint = editorPaintOptions(style, object.type, faint, chain.map(parent => parent.style))
  const common = {
    ...paint, name: String(object.id),
    draggable: !faint && object.locked !== true && objectEditable(scene, object),
  }
  const kind = primitiveSymbol(object.type)?.kind ?? 'rect'
  if (kind === 'text' || kind === 'polyline') {
    const world = objectWorldMatrix(scene, object)
    if (!world) return null
    const [a,b,c,d,x,y] = world
    if (kind === 'polyline') {
      const line = editorPolylineOptions(g, style)
      const points = Array.isArray(g.points) ? g.points.map(p => Array.isArray(p)?{x:p[0],y:p[1]}:{x:num(p?.x),y:num(p?.y)}) : []
      return { kind:style.pipeBand===true?'pipe':'polyline', faint, props:{...common, ...line, x,y,points,fill:line.closed || style.fillOpenPath===true && points.length>=3 ? polygonFill(paint.fill, style) : undefined},
        matrix:{a,b,c,d,e:x,f:y} }
    }
    const options = editorTextOptions(style)
    const width = Math.max(1, num(g.width, 120)), sourceScale = textHorizontalScale(style.textScaleX, width)
    const text = typeof g.text === 'string' ? g.text : ''
    const offset = importedTextOffset(style, options.fontSize, options.fontFamily, width, Math.max(1,num(g.height,60)), options.textAlign, options.verticalAlign, text, sourceScale)
    const scale = offset?.scale ?? sourceScale
    const dx = offset && !style.textAnchorInset ? offset.dx : textHorizontalAnchorOffset(style.textAnchorInset, options.fontSize, options.textAlign) * scale
    const dy = offset && !style.textLineHeight ? offset.dy : textTopAnchorOffset(style.textLineHeight, options.fontSize, options.verticalAlign)
    return { kind:'text', faint, props:{...common,...options,x,y,rotation:0,width:width/scale,
      height:Math.max(1,num(g.height,60)),text},
      matrix:{a:a*scale,b:b*scale,c,d,e:x+a*dx+c*dy,f:y+b*dx+d*dy} }
  }
  const frame=editorAffineLeafFrame(scene,object,chain)
  const props = {...common,...(frame?.props??{x:box.x,y:box.y,width:box.width,height:box.height,rotation:box.rotation})}
  const affine=frame?{matrix:frame.matrix}:{}
  if (kind === 'image') {
    const url = assetURL(g.assetHash)
    return url ? {kind:'image',faint,props:{...props,url},...affine} :
      {kind:'missing',faint,props:{...props,fill:'#eef2f6',stroke:'#8a97a5',strokeWidth:1,dashPattern:[4,3]},...affine}
  }
  return { kind, faint, props, ...affine }
}
