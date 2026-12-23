import { PUBLISHED_SCENE_POINT_LIMIT, SCENE_OBJECT_LIMIT } from '../../shared/scene/model/sceneLimits'

// Only points named by the loaded, immutable scene are admissible. A broken or
// partial response must never leave a previous value marked good.
const scenePointScopes=new WeakMap<object,readonly string[]>()
export function scenePointIDs(value:unknown):readonly string[] {
 if(!value||typeof value!=='object'||Array.isArray(value))throw Error('画面格式无效')
 const prior=scenePointScopes.get(value)
 if(prior)return prior
 const objects=(value as Record<string,unknown>).objects
 if(!Array.isArray(objects)||objects.length>SCENE_OBJECT_LIMIT)throw Error('画面对象无效')
 const ids=new Set<string>()
 for(const object of objects){
  if(!object||typeof object!=='object'||Array.isArray(object))throw Error('画面对象无效')
  const bindings=(object as Record<string,unknown>).bindings
  if(bindings===undefined||bindings===null)continue
  if(!Array.isArray(bindings))throw Error('画面绑定无效')
  for(const binding of bindings){
   if(!binding||typeof binding!=='object'||Array.isArray(binding))throw Error('画面绑定无效')
   const points=(binding as Record<string,unknown>).pointIds
   if(!Array.isArray(points)||!points.length)throw Error('画面绑定测点无效')
   for(const point of points){if(typeof point!=='string'||!/^[0-9a-f]{32}$/.test(point))throw Error('画面绑定测点无效');ids.add(point);if(ids.size>PUBLISHED_SCENE_POINT_LIMIT)throw Error('画面绑定测点过多')}
  }
 }
 const scope=Object.freeze([...ids])
 scenePointScopes.set(value,scope)
 return scope
}
