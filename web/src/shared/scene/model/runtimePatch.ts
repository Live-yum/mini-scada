import type {SceneModel,SceneShape} from './compileScene'

// A renderer consumes only these object changes. A missing or hidden shape
// removes the painted node; geometry and binding values are already evaluated.
export interface RuntimeObjectPatch {
 readonly objectIds: readonly string[]
 readonly shapeById: ReadonlyMap<string,SceneShape>
}

export interface RuntimePatch extends RuntimeObjectPatch {
 readonly baseModel: SceneModel | undefined
}

function immutableShapeIndex(index: Map<string, SceneShape>): ReadonlyMap<string, SceneShape> {
 const get = index.get.bind(index), has = index.has.bind(index)
 const entries = index.entries.bind(index), keys = index.keys.bind(index), values = index.values.bind(index)
 const immutable = (): never => { throw new TypeError('Scene shape index is read-only') }
 const view = Object.freeze(new Proxy(index, {
  get(target, key, receiver) {
   switch (key) {
    case 'size': return target.size
    case 'get': return get
    case 'has': return has
    case 'entries': case Symbol.iterator: return entries
    case 'keys': return keys
    case 'values': return values
    case 'forEach': return forEach
    case 'set': case 'delete': case 'clear': return immutable
    default: return Reflect.get(target,key,receiver)
   }
  },
 }))
 function forEach(callback: (shape: SceneShape, id: string, map: ReadonlyMap<string, SceneShape>) => void, thisArg?: unknown) {
  index.forEach((shape,id) => callback.call(thisArg,shape,id,view))
 }
 return view
}

// Keeps ordered object updates separate from the enumerable snapshot. Holding a
// patch must not retain all prior snapshots; the active canvas owns its baseline.
export function createRuntimePatch(base: SceneModel, shapes: readonly SceneShape[], slots: Iterable<number>): RuntimePatch {
 const objectIds: string[] = []
 const shapeById = new Map<string,SceneShape>()
 for(const slot of slots){
  const shape=shapes[slot]
  objectIds.push(shape.id)
  shapeById.set(shape.id,shape)
 }
 const baseline=typeof WeakRef==='function'?new WeakRef(base):null
 return Object.freeze({
  objectIds:Object.freeze(objectIds),shapeById:immutableShapeIndex(shapeById),
  get baseModel(){return baseline?.deref()},
 })
}

// Identity is the revision token. A skipped delta, full replacement, or
// collected predecessor always requires full reconciliation.
export function adjacentRuntimePatch(model:SceneModel, rendered:SceneModel|undefined):RuntimePatch|null {
 if(rendered===undefined)return null
 const patch=model.runtimePatch
 return patch?.baseModel===rendered&&Array.isArray(patch.objectIds)&&patch.shapeById instanceof Map?patch:null
}
