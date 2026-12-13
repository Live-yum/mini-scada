const storageKey='mini-scada.editor.catalog.favorites.v1'
type Store=Pick<Storage,'getItem'|'setItem'>

function localStore():Store|undefined {
  try {return typeof localStorage==='undefined'?undefined:localStorage} catch {return undefined}
}
export function readCatalogFavorites(allowed:ReadonlySet<string>,store:Store|undefined=localStore()):Set<string> {
  try {
    const raw=store?.getItem(storageKey)
    if(!raw||raw.length>16384)return new Set()
    const candidate:unknown=JSON.parse(raw)
    if(!Array.isArray(candidate))return new Set()
    return new Set(candidate.filter((value):value is string=>typeof value==='string'&&allowed.has(value)))
  } catch { return new Set() }
}
export function saveCatalogFavorites(keys:ReadonlySet<string>,store:Store|undefined=localStore()):void {
  try {store?.setItem(storageKey,JSON.stringify([...keys]))} catch { /* remains usable in this editor session */ }
}
