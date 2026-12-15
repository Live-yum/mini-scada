// Some existing V1 scenes (including the engineering fixture) store a
// polyline as [x,y] pairs. Accept a homogeneous bounded path for display,
// never rewrite it in the source document or in a property transaction.
export type TuplePath = [number, number][]
export function isTuplePath(value: unknown): value is TuplePath {
 if(!Array.isArray(value)||value.length<2||value.length>1000||!Array.isArray(value[0]))return false
 for(const pair of value){
  if(!Array.isArray(pair)||pair.length!==2||!Number.isFinite(pair[0])||!Number.isFinite(pair[1])||
     Math.abs(pair[0])>100000||Math.abs(pair[1])>100000)return false
 }
 return true
}
