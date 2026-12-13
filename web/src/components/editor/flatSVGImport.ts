import type { EditorPresetPrimitive } from './editorPresets'

export const MAX_SVG_BYTES = 256 * 1024
const SVG_NS = 'http://www.w3.org/2000/svg'
const XMLNS_NS = 'http://www.w3.org/2000/xmlns/'
import { CANVAS_MAX_SIZE as MAX_DIMENSION } from '../../shared/scene/model/sceneLimits'
const MAX_COORDINATE = 65536
const numberText=/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/
const styles=['fill','stroke','stroke-width','opacity']
const unsupported=()=>new Error('此 SVG 含不受支持的元素或属性；未导入任何图元')
const invalid=()=>new Error('SVG 坐标、画布范围或样式无效；未导入任何图元')

function numeric(value:string|null,fallback:number,absolute=MAX_COORDINATE):number{
 if(value===null)return fallback
 const text=value.trim()
 if(text.length>40||!numberText.test(text))throw invalid()
 const parsed=Number(text)
 if(!Number.isFinite(parsed)||Math.abs(parsed)>absolute)throw invalid()
 return parsed
}
function attributes(el:Element,known:readonly string[],root=false){
 for(const item of Array.from(el.attributes)){
  if(root&&item.namespaceURI===XMLNS_NS&&item.name==='xmlns'&&item.value===SVG_NS)continue
  if(item.namespaceURI!==null||!known.includes(item.name))throw unsupported()
 }
}
const named:Record<string,string>={black:'#000000',white:'#ffffff',red:'#ff0000',green:'#008000',blue:'#0000ff',none:'transparent',transparent:'transparent'}
function solid(value:string):string{
 const v=value.trim().toLowerCase()
 if(/^#[a-f0-9]{6}$/.test(v))return v
 if(/^#[a-f0-9]{3}$/.test(v))return '#'+[...v.slice(1)].map(c=>c+c).join('')
 if(Object.hasOwn(named,v))return named[v]
 throw invalid()
}
type Paint={fill:string;stroke:string;strokeWidth:number;opacity:number}
function paint(node:Element,base:Paint):Paint{
 const fill=node.getAttribute('fill'),stroke=node.getAttribute('stroke')
 const strokeWidth=numeric(node.getAttribute('stroke-width'),base.strokeWidth,64)
 const opacity=numeric(node.getAttribute('opacity'),base.opacity,1)
 if(strokeWidth<0||opacity<0)throw invalid()
 return {fill:fill===null?base.fill:solid(fill),stroke:stroke===null?base.stroke:solid(stroke),strokeWidth,opacity}
}
function list(text:string):number[]{
 const trimmed=text.trim()
 if(!trimmed||/^,|,$|,\s*,/.test(trimmed))throw invalid()
 const pieces=trimmed.split(/(?:\s*,\s*|\s+)/)
 if(pieces.length>512)throw invalid()
 return pieces.map(value=>numeric(value,0))
}

// Never mount, embed, fetch, or store source SVG. Parse only a strict inert XML
// subset, then emit validated Scene primitives through the normal undoable path.
export function parseFlatSVG(source:string):EditorPresetPrimitive[]{
 if(!source.trim()||source.length>MAX_SVG_BYTES||new TextEncoder().encode(source).length>MAX_SVG_BYTES)throw invalid()
 if(/<!\s*(?:doctype|entity)\b/i.test(source))throw unsupported()
 const doc=new DOMParser().parseFromString(source,'image/svg+xml')
 const root=doc.documentElement
 if(doc.getElementsByTagName('parsererror').length||!root||root.localName!=='svg'||root.prefix||root.namespaceURI!==SVG_NS)throw invalid()
 if(Array.from(doc.childNodes).some(node=>![1,8].includes(node.nodeType)))throw unsupported()
 // Root opacity would be group compositing for overlapping objects, not
 // per-object opacity. Reject it rather than rendering a different result.
 attributes(root,['viewBox','width','height','fill','stroke','stroke-width'],true)
 const vb=root.getAttribute('viewBox')
 const dimension=(key:string,fallback:number)=>numeric(root.getAttribute(key)?.trim().replace(/px$/,'')??null,fallback,MAX_DIMENSION)
 const coords=vb===null?[0,0,dimension('width',0),dimension('height',0)]:list(vb)
 if(coords.length!==4)throw invalid()
 const [left,top,width,height]=coords
 if(!width||!height||width<0||height<0||width>MAX_DIMENSION||height>MAX_DIMENSION)throw invalid()
 // Optional width/height are display metadata; geometry is normalized to
 // viewBox user units (no external sizing, CSS, or aspect transform).
 if(dimension('width',width)<=0||dimension('height',height)<=0)throw invalid()
 const rootStyle=paint(root,{fill:'#000000',stroke:'transparent',strokeWidth:1,opacity:1})
 const out:EditorPresetPrimitive[]=[]
 const inside=(x:number,y:number)=>x>=left&&y>=top&&x<=left+width&&y<=top+height
 for(const child of Array.from(root.childNodes)){
  if(child.nodeType===8||(child.nodeType===3&&!child.textContent?.trim()))continue
  if(child.nodeType!==1||out.length>=64)throw unsupported()
  const el=child as Element
  if(el.namespaceURI!==SVG_NS||el.prefix||Array.from(el.childNodes).some(n=>n.nodeType!==8&&(n.nodeType!==3||n.textContent?.trim())))throw unsupported()
  const v=(key:string,def=0)=>numeric(el.getAttribute(key),def)
  const type=el.localName
  const style=paint(el,rootStyle)
  if(type==='rect'||type==='circle'||type==='ellipse'){
   attributes(el,[...styles,...(type==='rect'?['x','y','width','height']:type==='circle'?['cx','cy','r']:['cx','cy','rx','ry'])])
   const rx=type==='circle'?v('r'):v('rx'),ry=type==='circle'?rx:v('ry')
   const x=type==='rect'?v('x'):v('cx')-rx,y=type==='rect'?v('y'):v('cy')-ry
   const w=type==='rect'?v('width'):rx*2,h=type==='rect'?v('height'):ry*2
   if(!inside(x,y)||!inside(x+w,y+h)||w<=0||h<=0)throw invalid()
   out.push({type:type==='rect'?'rect':'ellipse',x:x-left,y:y-top,width:w,height:h,style})
   continue
  }
  if(type==='line'||type==='polyline'||type==='polygon'){
   attributes(el,[...styles,...(type==='line'?['x1','y1','x2','y2']:['points'])])
   if(type==='polyline'&&style.fill!=='transparent')throw unsupported()
   const values=type==='line'?[v('x1'),v('y1'),v('x2'),v('y2')]:list(el.getAttribute('points')??'')
   if(values.length<(type==='polygon'?6:4)||values.length%2)throw invalid()
   const points=[]
   for(let i=0;i<values.length;i+=2){
    if(!inside(values[i],values[i+1]))throw invalid()
    points.push({x:values[i]-left,y:values[i+1]-top})
   }
   out.push({type:'polyline',x:0,y:0,points,closed:type==='polygon',style:type==='line'?{...style,fill:'transparent'}:style})
   continue
  }
  throw unsupported()
 }
 if(!out.length)throw invalid()
 return out
}
