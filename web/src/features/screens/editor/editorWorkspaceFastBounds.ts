// Large flat, contained primitive diagrams do not grow the workspace. Prove
// containment directly before building the full compilation/layout plan.
// The slower path still owns text, nested objects, transforms, motion and
// anything that may extend outside the authored canvas.
export function flatPrimitivesStayInCanvas(value:unknown):boolean {
 const scene=value as {canvas?:{width?:unknown;height?:unknown};objects?:readonly unknown[]}|null
 const width=scene?.canvas?.width,height=scene?.canvas?.height
 if(typeof width!=='number'||typeof height!=='number'||!Number.isFinite(width+height)||
   width<=0||height<=0||!Array.isArray(scene?.objects)||scene.objects.length<10_000)return false
 for(const entry of scene.objects){
  if(!entry||typeof entry!=='object'||Array.isArray(entry))return false
  const object=entry as {type?:unknown;parentId?:unknown;bindings?:unknown;transform?:unknown;geometry?:{width?:unknown;height?:unknown};style?:{stroke?:unknown;strokeWidth?:unknown}}
  if((object.type!=='rect'&&object.type!=='ellipse')||object.parentId!=null||
   (object.bindings!=null&&(!Array.isArray(object.bindings)||object.bindings.length>0)))return false
  const m=object.transform,geometry=object.geometry
  if(!Array.isArray(m)||m.length!==6||m[0]!==1||m[1]!==0||m[2]!==0||m[3]!==1)return false
  const x=m[4],y=m[5],w=geometry?.width,h=geometry?.height
  if(typeof x!=='number'||typeof y!=='number'||typeof w!=='number'||typeof h!=='number'||
   !Number.isFinite(x+y+w+h)||w<=0||h<=0)return false
  const stroke=object.style?.stroke
  const strokeWidth=object.style?.strokeWidth
  const pad=stroke&&stroke!=='none'&&typeof strokeWidth==='number'&&Number.isFinite(strokeWidth)?Math.max(0,strokeWidth)/2:0
  if(x-pad<0||y-pad<0||x+w+pad>width||y+h+pad>height)return false
 }
 return true
}
